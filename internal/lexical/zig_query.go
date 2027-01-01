package lexical

import (
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A namespace is either the source file itself or one of its named containers.
// A single budget covers imports, aliases, result types and receiver chains.
type zigResolver struct {
	imported func(*file, string) *file
	steps    int
}

type zigValue struct {
	file     *file
	key      string
	decl     *zigDecl
	instance bool
	bound    bool
	tuple    bool
	depth    int
	args     *zigBindings
}

// A type parameter belongs to the site that instantiated the container.
// Keeping this context on the query avoids sharing substitutions between
// e.g. Box(Left) and Box(Right), even when both use the same declaration.
type zigBindings struct {
	file  *file
	paths []string
	outer *zigBindings
}

func (r *zigResolver) unwrap(v zigValue) zigValue {
	for v.decl != nil && v.decl.kind != 12 && v.decl.value != "" {
		v = r.eval(v.file, v.decl.value, v.args)
	}
	return v
}

func zigSlot(key, prefix string) int {
	raw, ok := strings.CutPrefix(key, prefix)
	if !ok {
		return -1
	}
	i, err := strconv.Atoi(raw)
	if err != nil {
		return -1
	}
	return i
}

func (r *zigResolver) typeArgument(args *zigBindings, slot int) zigValue {
	if args == nil || slot < 0 || slot >= len(args.paths) {
		return zigValue{}
	}
	v := r.unwrap(r.eval(args.file, args.paths[slot], args.outer))
	if v.instance {
		return zigValue{}
	}
	return v
}

func (r *zigResolver) start(src *file, key string, args *zigBindings) zigValue {
	if strings.HasPrefix(key, zigTupleValue) {
		return zigValue{file: src, key: key, tuple: true, args: args}
	}
	if key == zigSelf {
		return zigValue{file: src, args: args}
	}
	if strings.HasPrefix(key, zigTypeVar) {
		return r.typeArgument(args, zigSlot(key, zigTypeVar))
	}
	if key == zigStd || strings.HasSuffix(key, "."+zigCall) || zigSlot(key, zigAnonymous) >= 0 {
		return zigValue{file: src, key: key, args: args}
	}
	if spec, ok := strings.CutPrefix(key, "@"); ok {
		return zigValue{file: r.imported(src, spec)}
	}
	if d := src.zig.decls[key]; d != nil && d.kind != 0 {
		return zigValue{file: src, key: key, decl: d, args: args}
	}
	return zigValue{}
}

func (r *zigResolver) eval(src *file, expr string, args *zigBindings) zigValue {
	if src == nil || src.zig == nil || expr == "" || r.steps >= 64 {
		return zigValue{}
	}
	r.steps++
	key, rest, _ := strings.Cut(expr, zigStep)
	var v zigValue
	if strings.HasPrefix(key, zigChoice) {
		// Destructuring selects one slot before comparing branch types.
		var field string
		if strings.HasPrefix(rest, zigTuple) {
			field, rest, _ = strings.Cut(rest, zigStep)
		}
		v = r.choice(src, zigSlot(key, zigChoice), field, args)
	} else {
		v = r.start(src, key, args)
	}
	for rest != "" {
		r.steps++
		v = r.unwrap(v)
		if v.file == nil || v.file.zig == nil || r.steps >= 64 {
			return zigValue{}
		}
		key, rest, _ = strings.Cut(rest, zigStep)
		switch {
		case key == zigInstance:
			v.instance = true
		case key == zigTypeOf:
			// A field's value supplies the namespace for .init or .tag.
			// Looking up a method on the value itself still requires self.
			if !v.instance || v.tuple {
				return zigValue{}
			}
			v.instance, v.bound = false, false
		case key == zigSlice:
			v.depth++
		case key == zigElement && v.depth > 0:
			v.depth--
			v.instance = true
		case v.depth > 0 || key == zigElement:
			return zigValue{}
		case strings.HasPrefix(key, zigCall):
			v = r.call(v, src, zigSlot(key, zigCall), args)
		case strings.HasPrefix(key, zigTuple):
			v = r.tupleField(v, zigSlot(key, zigTuple))
		case strings.HasPrefix(key, zigArgument):
			v = r.parameter(v, zigSlot(key, zigArgument))
		default:
			projected := v.key == zigList || v.key == zigManagedList || v.key == zigMapEntry || v.key == zigMapKV
			v = r.member(v, src, key)
			if projected && rest == "" {
				// The stdlib field is not a reference to the element's
				// declaration. Keep only the type for subsequent lookups.
				v.decl = nil
			}
		}
	}
	return v
}

func (f *zigFile) paths(index int) []string {
	if index < 0 || index >= len(f.pathLists) {
		return nil
	}
	return f.pathLists[index]
}

func (r *zigResolver) choice(src *file, index int, field string, args *zigBindings) zigValue {
	var common zigValue
	for i, path := range src.zig.paths(index) {
		if field != "" {
			path = zigAppend(path, field)
		}
		v := r.unwrap(r.eval(src, path, args))
		if v.file == nil || i > 0 && v != common {
			return zigValue{}
		}
		common = v
	}
	return common
}

func (r *zigResolver) tupleField(v zigValue, slot int) zigValue {
	if !v.tuple || slot < 0 {
		return zigValue{}
	}
	var paths []string
	if v.decl != nil {
		paths = v.decl.sig.tuple
	} else {
		paths = v.file.zig.paths(zigSlot(v.key, zigTupleValue))
	}
	if slot >= len(paths) {
		return zigValue{}
	}
	return r.eval(v.file, paths[slot], v.args)
}

func (r *zigResolver) parameter(v zigValue, slot int) zigValue {
	// Only project parameters of a resolved standard-library container.
	// An allocator is not an element and a map key is not the value.
	switch v.key {
	case zigList + ".append":
		if slot == 1 {
			return r.typeArgument(v.args, 0)
		}
	case zigManagedList + ".append", zigList + ".appendAssumeCapacity", zigManagedList + ".appendAssumeCapacity":
		if slot == 0 {
			return r.typeArgument(v.args, 0)
		}
	case zigMap + ".put", zigMap + ".putNoClobber":
		if slot == 1 || slot == 2 {
			return r.typeArgument(v.args, slot-1)
		}
	case zigMap + ".putAssumeCapacity", zigMap + ".putAssumeCapacityNoClobber",
		zigManagedMap + ".put", zigManagedMap + ".putNoClobber",
		zigManagedMap + ".putAssumeCapacity", zigManagedMap + ".putAssumeCapacityNoClobber":
		if slot == 0 || slot == 1 {
			return r.typeArgument(v.args, slot)
		}
	}
	if v.decl == nil || v.decl.sig == nil || slot < 0 {
		return zigValue{}
	}
	if v.bound {
		slot++
	}
	if slot >= len(v.decl.sig.types) {
		return zigValue{}
	}
	return r.eval(v.file, v.decl.sig.types[slot], v.args)
}

// Standard library containers project their argument types. These synthetic
// operations never produce locations or require loading stdlib sources.
const (
	zigMap         = "@arrayHashMap"
	zigManagedMap  = "@managedArrayHashMap"
	zigMapEntry    = "@arrayHashMapEntry"
	zigMapKV       = "@arrayHashMapKV"
	zigList        = "@arrayList"
	zigManagedList = "@managedArrayList"
)

// Removed or replaced entries are copies (KV). Live entries and insertion
// results expose pointers instead. Keep both distinct from the key/value
// slices so an unrelated field cannot inherit an element's type.
func (r *zigResolver) mapCall(v zigValue, method string) zigValue {
	switch method {
	case "getEntry", "getEntryContext", "getEntryAdapted",
		"getOrPut", "getOrPutContext", "getOrPutAdapted", "getOrPutContextAdapted",
		"getOrPutAssumeCapacity", "getOrPutAssumeCapacityContext", "getOrPutAssumeCapacityAdapted",
		"getOrPutValue", "getOrPutValueContext":
		return zigValue{file: v.file, key: zigMapEntry, args: v.args, instance: true}
	case "pop", "popContext", "fetchPut", "fetchPutContext", "fetchPutAssumeCapacity", "fetchPutAssumeCapacityContext",
		"fetchSwapRemove", "fetchSwapRemoveContext", "fetchSwapRemoveAdapted", "fetchSwapRemoveContextAdapted",
		"fetchOrderedRemove", "fetchOrderedRemoveContext", "fetchOrderedRemoveAdapted", "fetchOrderedRemoveContextAdapted":
		return zigValue{file: v.file, key: zigMapKV, args: v.args, instance: true}
	case "keys", "values":
		slot := 0
		if method == "values" {
			slot = 1
		}
		element := r.typeArgument(v.args, slot)
		element.depth++
		return element
	}
	return zigValue{}
}

func (r *zigResolver) call(v zigValue, src *file, index int, outer *zigBindings) zigValue {
	args := v.args
	factory := v.decl != nil && v.decl.sig != nil && v.decl.sig.factory
	if factory || strings.HasPrefix(v.key, zigStd+".") {
		args = nil
		if paths := src.zig.paths(index); paths != nil {
			args = &zigBindings{file: src, paths: paths, outer: outer}
		}
	}
	switch v.key {
	case zigStd + ".ArrayList", zigStd + ".ArrayListUnmanaged", zigStd + ".array_list.Aligned":
		return zigValue{file: src, key: zigList, args: args}
	case zigStd + ".array_list.Managed", zigStd + ".array_list.AlignedManaged":
		return zigValue{file: src, key: zigManagedList, args: args}
	case zigStd + ".mem.Allocator.create":
		if args == nil || len(args.paths) != 1 {
			return zigValue{}
		}
		result := r.typeArgument(args, 0)
		result.instance = true
		return result
	case zigStd + ".ArrayHashMap", zigStd + ".AutoArrayHashMap":
		return zigValue{file: src, key: zigManagedMap, args: args}
	case zigStd + ".array_hash_map.Custom", zigStd + ".array_hash_map.Auto",
		zigStd + ".ArrayHashMapUnmanaged", zigStd + ".AutoArrayHashMapUnmanaged":
		return zigValue{file: src, key: zigMap, args: args}
	}
	if method, ok := strings.CutPrefix(v.key, zigMap+"."); ok {
		return r.mapCall(v, method)
	}
	if method, ok := strings.CutPrefix(v.key, zigManagedMap+"."); ok {
		return r.mapCall(v, method)
	}
	if v.decl == nil || v.decl.sig == nil || v.tuple {
		return zigValue{}
	}
	if len(v.decl.sig.tuple) > 0 {
		v.tuple = true
		return v
	}
	return r.eval(v.file, v.decl.value, args)
}

func (r *zigResolver) member(v zigValue, src *file, key string) zigValue {
	name := zigJoin(v.key, key)
	switch v.key {
	case zigStd, zigStd + ".array_hash_map", zigStd + ".array_list", zigStd + ".mem":
		return zigValue{file: v.file, key: name, args: v.args}
	case zigStd + ".mem.Allocator":
		if v.instance && key == "create" {
			return zigValue{file: v.file, key: name}
		}
	case zigMap, zigManagedMap:
		if v.instance {
			return zigValue{file: v.file, key: name, args: v.args}
		}
	case zigList, zigManagedList:
		if v.instance && (key == "append" || key == "appendAssumeCapacity") {
			return zigValue{file: v.file, key: name, args: v.args}
		}
		if v.instance && key == "items" {
			element := r.typeArgument(v.args, 0)
			element.depth++
			return element
		}
	case zigMapEntry, zigMapKV:
		var slot int
		switch name {
		case zigMapEntry + ".key_ptr", zigMapKV + ".key":
		case zigMapEntry + ".value_ptr", zigMapKV + ".value":
			slot = 1
		default:
			return zigValue{}
		}
		element := r.typeArgument(v.args, slot)
		element.instance = true
		return element
	}
	d := v.file.zig.decls[name]
	// A public alias may point to a private import in its own declaring
	// module. Visibility is checked separately at each actual access.
	if d == nil || d.kind == 0 || !d.public && src != v.file || v.tuple || !r.accepts(v, d) {
		return zigValue{}
	}
	return zigValue{file: v.file, key: name, decl: d, bound: v.instance, instance: d.kind == 8, args: v.args}
}

// Type.method(instance, arg) is a namespace lookup. instance.method(arg)
// requires the first parameter to accept this receiver, even if a different
// static function happens to have the requested name.
func (r *zigResolver) accepts(v zigValue, d *zigDecl) bool {
	if !v.instance {
		return d.kind != 8
	}
	if d.kind == 8 || d.kind == 22 {
		return true
	}
	if d.sig == nil || len(d.sig.params) == 0 || len(d.sig.types) == 0 {
		return false
	}
	if d.sig.params[0] == "anytype" {
		return true
	}
	receiver := r.unwrap(r.eval(v.file, d.sig.types[0], v.args))
	return receiver.file == v.file && receiver.key == v.key && receiver.depth == 0 && !receiver.instance
}

func zigResolve(src *file, expr string, imported func(*file, string) *file) zigValue {
	r := zigResolver{imported: imported}
	return r.eval(src, expr, nil)
}

func (v zigValue) location() protocol.Location {
	if v.decl == nil {
		return protocol.Location{}
	}
	return protocol.Location{URI: v.file.uri, Range: v.decl.span}
}

// Zig permits both Type.method(instance, value) and instance.method(value).
func (idx *Index) ZigBoundMethod(uri string, at protocol.Position) bool {
	f := idx.files[protocol.FilePath(uri)]
	if hit, ok := f.refAt(at); ok && hit.target.module == zigMember {
		v := zigResolve(f, hit.target.name, idx.imported)
		return v.bound && v.decl != nil && v.decl.kind == 12 && len(v.decl.sig.params) > 0
	}
	return false
}

func (idx *Index) suggestZig(f *file, at protocol.Position, items *suggestions, load func(string)) {
	imported := idx.imported
	if load != nil {
		imported = idx.loadModule(load)
	}
	for _, hit := range f.refs {
		if hit.target.module != zigMember || !hit.span.Contains(at) && hit.span.End != at {
			continue
		}
		sep := strings.LastIndex(hit.target.name, zigStep)
		if sep < 0 {
			return
		}
		r := zigResolver{imported: imported}
		v := r.unwrap(r.eval(f, hit.target.name[:sep], nil))
		if v.file == nil || v.file.zig == nil || v.depth > 0 || v.tuple {
			return
		}
		prefix := ""
		if v.key != "" {
			prefix = v.key + "."
		}
		for key, decl := range v.file.zig.decls {
			name, ok := strings.CutPrefix(key, prefix)
			if !ok || strings.Contains(name, ".") || !decl.public && v.file != f || decl.kind == 0 {
				continue
			}
			check := r
			if !check.accepts(v, decl) {
				continue
			}
			kind := 21
			switch decl.kind {
			case 8:
				if !v.instance {
					continue
				}
				kind = 5
			case 12:
				kind = 3
			case 22:
				kind = 20
			case 23:
				kind = 22
			case 10:
				kind = 13
			}
			if strings.HasPrefix(key, zigAnonymous) {
				key = name
			}
			items.add(name, key, kind)
		}
		return
	}
}
