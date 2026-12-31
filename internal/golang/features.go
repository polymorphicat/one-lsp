package golang

import (
	"go/types"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func qual(p *types.Package) string { return p.Name() }
func (idx *Index) Definition(uri string, p protocol.Position) []protocol.Location {
	if fn := idx.importedFunction(uri, p); fn != nil {
		if loc := idx.location(fn); loc.URI != "" {
			return []protocol.Location{loc}
		}
	}
	u := idx.checkedFile(protocol.FilePath(uri))
	if b := u.at(p); b != nil {
		if loc := idx.location(b.obj); loc.URI != "" {
			return []protocol.Location{loc}
		}
	} else if u != nil {
		for _, site := range u.imports {
			if site.span.Contains(p) {
				return []protocol.Location{site.target}
			}
		}
	}
	return []protocol.Location{}
}
func (idx *Index) Hover(uri string, p protocol.Position) *protocol.Hover {
	u := idx.checkedFile(protocol.FilePath(uri))
	b := u.at(p)
	if b == nil {
		return nil
	}
	prefix := ""
	if pkg := b.obj.Pkg(); pkg != nil {
		prefix = pkg.Path() + "\n\n"
	}
	var description string
	if sig := u.signatures[b.span.Start]; sig != nil {
		instantiated := strings.TrimPrefix(types.TypeString(sig, u.qualify), "func")
		description = "func " + b.obj.Name() + instantiated + " // " + types.TypeString(b.obj.Type(), u.qualify)
	} else {
		description = types.ObjectString(b.obj, u.qualify)
	}
	return &protocol.Hover{Contents: prefix + "```go\n" + description + "\n```", Range: b.span}
}

// Follow the inverse import graph, including transitive uses via embedded
// fields. Exported names from outside the workspace can be re-exported.
func (idx *Index) dependents(obj types.Object) map[string]bool {
	if obj == nil {
		return nil
	}
	tf := idx.fset.File(obj.Pos())
	if tf == nil {
		return nil
	}
	root := filepath.Dir(tf.Name())
	dirs := map[string]bool{root: true}
	if !obj.Exported() {
		return dirs
	}
	if _, dep := idx.external[root]; dep || len(idx.dirs[root]) == 0 || idx.module(root) == "" {
		return nil
	}
	// Key by resolved directory, since vendoring and local replace can
	// give a package a different import path from the one in its go.mod.
	rev := map[string][]string{}
	resolve := idx.queryResolver()
	for dir, files := range idx.dirs {
		seen := map[string]bool{}
		mod := idx.module(dir)
		for _, s := range files {
			for _, imp := range s.imports {
				to := resolve(mod, imp)
				if to != "" && !seen[to] {
					rev[to] = append(rev[to], dir)
					seen[to] = true
				}
			}
		}
	}
	queue := []string{root}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		for _, caller := range rev[dir] {
			if !dirs[caller] {
				dirs[caller] = true
				queue = append(queue, caller)
			}
		}
	}
	return dirs
}

// ReferenceChecks counts the files that passed the name and reverse-import
// filters for this query. Files with errors may still yield useful bindings.
type ReferenceChecks struct {
	Candidates  int `json:"candidates"`
	Checked     int `json:"checked"`
	Incomplete  int `json:"incomplete"`
	Unavailable int `json:"unavailable"`
	WithErrors  int `json:"withErrors"`
}

func (idx *Index) uses(obj types.Object, onlyCalls bool) []protocol.Location {
	return idx.findUses(obj, useQuery{callsOnly: onlyCalls})
}

type useQuery struct {
	callsOnly   bool
	checks      *ReferenceChecks
	functionDir string // only set for ordinary navigation to a package function
}

func (idx *Index) findUses(obj types.Object, query useQuery) []protocol.Location {
	out := []protocol.Location{}
	if !obj.Pos().IsValid() {
		return out
	}
	var dirs map[string]bool
	var resolve importResolver
	if query.functionDir == "" {
		dirs = idx.dependents(obj)
	} else {
		resolve = idx.queryResolver()
	}
	// The same declaration can be parsed once for a production package
	// and once for its internal tests. Compare physical offsets across those
	// two file sets, never just the identifier or method name.
	decl := idx.fset.File(obj.Pos())
	same := func(other types.Object) bool {
		if other.Pos() == obj.Pos() {
			return true
		}
		if decl == nil || other.Name() != obj.Name() {
			return false
		}
		file := idx.fset.File(other.Pos())
		return file != nil && file != decl && file.Name() == decl.Name() && file.Offset(other.Pos()) == decl.Offset(obj.Pos())
	}
	h := identifierHash(obj.Name())
	for path, src := range idx.files {
		if !src.mayContain(h) {
			continue
		}
		if dirs != nil && !dirs[filepath.Dir(path)] {
			continue
		}
		if query.functionDir != "" {
			if hits, ok := idx.qualifiedUses(src, query.functionDir, obj.Name(), resolve); ok {
				out = append(out, hits...)
				continue
			}
		}
		u := idx.referenceUnit(path, query.checks)
		if u == nil {
			continue
		}
		for _, r := range u.refs {
			if !r.decl && (!query.callsOnly || r.call) && same(r.obj) {
				out = append(out, protocol.Location{URI: protocol.FileURI(path), Range: r.span})
			}
		}
	}
	slices.SortFunc(out, compareLoc)
	return out
}

func (idx *Index) referenceUnit(path string, checks *ReferenceChecks) *unit {
	if checks == nil {
		return idx.checkedFile(path)
	}
	checks.Candidates++
	state, u := idx.checkState(path)
	switch {
	case u == nil:
		checks.Unavailable++
	case state.State == "checked":
		checks.Checked++
	default:
		checks.Incomplete++
	}
	if u != nil && len(u.problems) > 0 {
		checks.WithErrors++
	}
	return u
}

func (idx *Index) References(uri string, p protocol.Position, include bool) []protocol.Location {
	return idx.ReferencesWithChecks(uri, p, include, nil)
}

func (idx *Index) ReferencesWithChecks(uri string, p protocol.Position, include bool, checks *ReferenceChecks) []protocol.Location {
	var obj types.Object
	if checks == nil {
		if fn := idx.importedFunction(uri, p); fn != nil {
			obj = fn
		}
	}
	if obj == nil {
		b := idx.at(uri, p)
		if b == nil {
			return []protocol.Location{}
		}
		obj = b.obj
	}
	query := useQuery{checks: checks}
	if checks == nil {
		query.functionDir = idx.functionDir(obj)
	}
	out := idx.findUses(obj, query)
	if include {
		if loc := idx.location(obj); loc.URI != "" {
			out = append(out, loc)
			slices.SortFunc(out, compareLoc)
		}
	}
	return out
}

// associated returns declarations related by a full method set. In particular
// a promoted method can implement an interface on an embedding type even if
// its original receiver does not implement the rest of that interface.
func (idx *Index) associated(obj types.Object) []types.Object {
	var name string
	target := obj.Type()
	switch x := obj.(type) {
	case *types.Func:
		sig := x.Type().(*types.Signature)
		if sig.Recv() == nil {
			return nil
		}
		name, target = x.Name(), sig.Recv().Type()
	case *types.TypeName, *types.Var:
	default:
		return nil
	}
	if target == nil {
		return nil
	}
	if ptr, ok := target.(*types.Pointer); ok {
		target = ptr.Elem()
	}
	iface, _ := target.Underlying().(*types.Interface)
	if iface != nil && iface.Empty() {
		return nil
	}
	var candidates []*types.TypeName
	for path, s := range idx.files {
		if !slices.ContainsFunc(s.outline, func(item protocol.CallItem) bool { return item.Kind == 23 || item.Kind == 5 || item.Kind == 11 }) {
			continue
		}
		u := idx.checkedFile(path)
		if u == nil {
			continue
		}
		for _, r := range u.refs {
			n, ok := r.obj.(*types.TypeName)
			if !ok || !r.decl || n.IsAlias() || n.Pkg() == nil || n.Parent() != n.Pkg().Scope() {
				continue
			}
			candidates = append(candidates, n)
		}
	}
	lookup := func(t types.Type) types.Object {
		m, _, _ := types.LookupFieldOrMethod(t, true, obj.Pkg(), name)
		return m
	}
	receivers := []types.Type{target}
	if name != "" && iface == nil {
		receivers = nil
		for _, n := range candidates {
			if _, ok := n.Type().Underlying().(*types.Interface); ok {
				continue
			}
			if m := lookup(types.NewPointer(n.Type())); m != nil && m.Pos() == obj.Pos() {
				receivers = append(receivers, n.Type())
			}
		}
	}
	var out []types.Object
	seen := map[protocol.Location]bool{}
	for _, n := range candidates {
		t := n.Type()
		other, _ := t.Underlying().(*types.Interface)
		if (iface == nil) == (other == nil) {
			continue
		}
		var related types.Object = n
		if iface != nil {
			if !satisfies(t, iface) {
				continue
			}
			if name != "" {
				related = lookup(types.NewPointer(t))
			}
		} else {
			if other.Empty() || !slices.ContainsFunc(receivers, func(t types.Type) bool { return satisfies(t, other) }) {
				continue
			}
			if name != "" {
				related = lookup(t)
			}
		}
		if related == nil {
			continue
		}
		if loc := idx.location(related); loc.URI != "" && !seen[loc] {
			seen[loc] = true
			out = append(out, related)
		}
	}
	return out
}

func satisfies(t types.Type, iface *types.Interface) bool {
	return types.Implements(t, iface) || types.Implements(types.NewPointer(t), iface)
}

func (idx *Index) Implementations(uri string, p protocol.Position) []protocol.Location {
	out := []protocol.Location{}
	if b := idx.at(uri, p); b != nil {
		for _, o := range idx.associated(b.obj) {
			out = append(out, idx.location(o))
		}
	}
	slices.SortFunc(out, compareLoc)
	return out
}

// Impact preserves the exact references API. A related call through an
// interface is a possible dispatch, never proof of a runtime target.
type Impact struct {
	Direct     []protocol.Location `json:"direct"`
	Contracts  []protocol.Location `json:"associatedDeclarations"`
	Related    []protocol.Location `json:"associatedCalls"`
	Incomplete bool                `json:"incomplete"`
	Scope      string              `json:"scope"`
}

func (idx *Index) Impact(uri string, p protocol.Position) Impact {
	out := Impact{Direct: idx.References(uri, p, false), Contracts: []protocol.Location{}, Related: []protocol.Location{}, Scope: "workspace"}
	b := idx.at(uri, p)
	if b == nil {
		out.Incomplete = true
		return out
	}
	for _, o := range idx.associated(b.obj) {
		out.Contracts = append(out.Contracts, idx.location(o))
		out.Related = append(out.Related, idx.uses(o, true)...)
	}
	slices.SortFunc(out.Contracts, compareLoc)
	slices.SortFunc(out.Related, compareLoc)
	out.Related = slices.Compact(out.Related)
	for dir := range idx.dirs {
		if m := idx.mods[idx.module(dir)]; m == nil || m.Go == nil {
			out.Incomplete = true
		}
	}
	for _, c := range idx.packages {
		if len(idx.dirs[c.dir]) > 0 && (c.reason != "" || c.errors) {
			out.Incomplete = true
		}
	}
	return out
}

func (idx *Index) callable(obj types.Object) *protocol.CallItem {
	if _, ok := obj.(*types.Func); !ok {
		return nil
	}
	loc := idx.location(obj)
	if loc.URI == "" {
		return nil
	}
	for _, fn := range idx.Functions(loc.URI) {
		if fn.Selection.Start == loc.Range.Start {
			return &fn
		}
	}
	item := protocol.CallItem{Name: obj.Name(), URI: loc.URI, Range: loc.Range, Selection: loc.Range, Kind: 12}
	if obj.Pkg() != nil {
		item.Detail = obj.Pkg().Path()
	}
	return &item
}
func (idx *Index) PrepareCalls(uri string, p protocol.Position) []protocol.CallItem {
	if b := idx.at(uri, p); b != nil {
		if fn := idx.callable(b.obj); fn != nil {
			return []protocol.CallItem{*fn}
		}
	}
	return []protocol.CallItem{}
}
func (idx *Index) Calls(item protocol.CallItem, incoming bool) []protocol.Call {
	out := []protocol.Call{}
	b := idx.at(item.URI, item.Selection.Start)
	if b == nil || b.obj.Name() != item.Name {
		return out
	}
	groups := map[protocol.CallItem]int{}
	add := func(fn protocol.CallItem, at protocol.Range) {
		i, ok := groups[fn]
		if !ok {
			i = len(out)
			groups[fn] = i
			if incoming {
				out = append(out, protocol.Call{From: &fn})
			} else {
				out = append(out, protocol.Call{To: &fn})
			}
		}
		out[i].Ranges = append(out[i].Ranges, at)
	}
	if incoming {
		for _, loc := range idx.uses(b.obj, true) {
			for _, fn := range idx.Functions(loc.URI) {
				if fn.Range.Contains(loc.Range.Start) {
					add(fn, loc.Range)
					break
				}
			}
		}
	} else if fn := idx.callable(b.obj); fn != nil {
		u := idx.checkedFile(protocol.FilePath(fn.URI))
		if u != nil {
			for _, r := range u.refs {
				if r.call && fn.Range.Contains(r.span.Start) {
					if callee := idx.callable(r.obj); callee != nil {
						add(*callee, r.span)
					}
				}
			}
		}
	}
	return out
}
