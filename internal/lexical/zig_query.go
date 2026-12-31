package lexical

import (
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
}

func (r *zigResolver) unwrap(v zigValue) zigValue {
	for v.decl != nil && v.decl.kind != 12 && v.decl.value != "" {
		v = r.eval(v.file, v.decl.value)
	}
	return v
}

func (r *zigResolver) start(src *file, key string) zigValue {
	if key == zigSelf {
		return zigValue{file: src}
	}
	if strings.HasSuffix(key, "."+zigCall) {
		return zigValue{file: src, key: key}
	}
	if spec, ok := strings.CutPrefix(key, "@"); ok {
		return zigValue{file: r.imported(src, spec)}
	}
	if d := src.zig.decls[key]; d != nil && d.kind != 0 {
		return zigValue{file: src, key: key, decl: d}
	}
	return zigValue{}
}

func (r *zigResolver) eval(src *file, expr string) zigValue {
	if src == nil || src.zig == nil || expr == "" || r.steps >= 64 {
		return zigValue{}
	}
	r.steps++
	key, rest, _ := strings.Cut(expr, zigStep)
	v := r.start(src, key)
	for rest != "" {
		r.steps++
		v = r.unwrap(v)
		if v.file == nil || v.file.zig == nil || r.steps >= 64 {
			return zigValue{}
		}
		key, rest, _ = strings.Cut(rest, zigStep)
		switch key {
		case zigInstance:
			v.instance = true
		case zigCall:
			if v.decl == nil || v.decl.kind != 12 {
				return zigValue{}
			}
			v = r.eval(v.file, v.decl.value)
		default:
			name := zigJoin(v.key, key)
			d := v.file.zig.decls[name]
			// A public alias may point to a private import in its own
			// declaring module. Visibility is checked at each actual access.
			if d == nil || d.kind == 0 || !d.public && src != v.file {
				return zigValue{}
			}
			v = zigValue{file: v.file, key: name, decl: d, bound: v.instance}
		}
	}
	return v
}

func zigResolve(src *file, expr string, imported func(*file, string) *file) zigValue {
	r := zigResolver{imported: imported}
	return r.eval(src, expr)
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
		return v.bound && v.decl != nil && v.decl.kind == 12 && len(v.decl.params) > 0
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
		v := r.unwrap(r.eval(f, hit.target.name[:sep]))
		if v.file == nil || v.file.zig == nil {
			return
		}
		prefix := ""
		if v.key != "" {
			prefix = v.key + "."
		}
		for key, decl := range v.file.zig.decls {
			name, ok := strings.CutPrefix(key, prefix)
			if !ok || !decl.public && v.file != f || decl.kind == 0 {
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
			items.add(name, key, kind)
		}
		return
	}
}
