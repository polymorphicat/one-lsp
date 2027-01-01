package lexical

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// For an ordinary definition an incompatible literal can still point at the
// one method to diagnose. It cannot establish the type or dispatch of a call.
func (idx *Index) csNavigationTarget(f *file, r ref) (*file, protocol.Range, *csMethod) {
	def := idx.resolve(f, r)
	source := idx.files[protocol.FilePath(def.URI)]
	if source == nil || source.cs == nil {
		return nil, protocol.Range{}, nil
	}
	m := source.csMethodAt(def.Range)
	if m != nil {
		site := f.cs.sites[r.span.Start]
		args := f.cs.callArguments(r.span.Start, site)
		if _, ok := site.matches(m, args, m.extension && site.member); !ok {
			return nil, protocol.Range{}, nil
		}
	}
	return source, def.Range, m
}

func (idx *Index) csTypeAt(f *file, span protocol.Range) csOwnerInfo {
	for key := range f.cs.types {
		if f.exports[key].span == span {
			owner, _ := idx.csDeclared(idx.root(f.dir), key)
			if owner.location.URI == f.uri && owner.location.Range == span {
				return owner
			}
		}
	}
	return csOwnerInfo{}
}

// CSharpTypeDefinition resolves the declared type in the declaration's scope.
// Inferred locals follow the live factory/property chain, never cached targets.
func (idx *Index) CSharpTypeDefinition(uri string, at protocol.Position, suppliers func([]string)) []protocol.Location {
	empty := []protocol.Location{}
	path := protocol.FilePath(uri)
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || f.cs == nil {
		return empty
	}
	if suppliers != nil {
		names := map[string]bool{}
		f.csMemberInputs(r, names)
		if name := idx.LookupName(path, at); name != "" {
			names[name] = true
		}
		suppliers(slices.Collect(maps.Keys(names)))
	}
	source, span, method := idx.csNavigationTarget(f, r)
	if source == nil {
		return empty
	}
	scope, name := source.cs.sites[span.Start].scope, source.cs.locals[span]
	if method != nil {
		scope, name = method.owner, method.result
	} else if name == "" {
		if owner := idx.csTypeAt(source, span); owner.key != "" {
			return []protocol.Location{owner.location}
		}
		return empty
	} else if scope == "" {
		for _, value := range source.cs.values {
			if source.exports[value.owner+"."+value.name].span == span {
				scope = value.owner
				break
			}
		}
	}
	var owner csOwnerInfo
	if name == "var" {
		p, known := source.cs.paths[span.End]
		if !known {
			return empty
		}
		// Each step can reveal a previously unloaded return type.
		loaded := map[string]bool{}
		for {
			key, static, hint := idx.csFollowPath(source, p, true)
			leaf := lookupName("csharp", hint)
			if suppliers != nil && leaf != "" && !loaded[leaf] && len(loaded) <= len(p.steps) {
				loaded[leaf] = true
				suppliers([]string{leaf})
				continue
			}
			if key == "" || static {
				return empty
			}
			owner, _ = idx.csDeclared(idx.root(source.dir), key)
			break
		}
	} else {
		if name == "" || name == "dynamic" || name == "void" {
			return empty
		}
		// Retain the full generic arguments in the local binding for
		// indexer and foreach resolution. Only a type click requires arity.
		if base, args, generic := strings.Cut(name, "<"); generic {
			args, closed := strings.CutSuffix(args, ">")
			if !closed || strings.ContainsAny(args, "<>()[]") {
				return empty
			}
			name = base + "`" + strconv.Itoa(1+strings.Count(args, ","))
		}
		if suppliers != nil {
			suppliers([]string{lookupName("csharp", name)})
		}
		owner = idx.csFindOwner(source, scope, name)
	}
	if owner.location.URI == "" {
		return empty
	}
	return []protocol.Location{owner.location}
}

// Implementation lookup is directional. A concrete method implementing a
// contract has no edge to its siblings, even if all share one rename group.
type csHierarchy struct {
	children map[string][]csOwnerInfo
	parent   map[string]csOwnerInfo
}

func (idx *Index) csHierarchy(ctx context.Context, path string) csHierarchy {
	h := csHierarchy{map[string][]csOwnerInfo{}, map[string]csOwnerInfo{}}
	related := idx.RelatedFiles(path)
	for candidate, f := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if f.cs == nil || !related(candidate) {
			continue
		}
		for key, t := range f.cs.types {
			if len(t.bases) == 0 {
				continue
			}
			child, _ := idx.csDeclared(idx.root(f.dir), key)
			if child.location.URI != f.uri {
				continue
			}
			for _, name := range t.bases {
				base := idx.csFindOwner(f, key, name)
				if base.location.URI == "" || base.key == key {
					continue
				}
				if !base.typ.contract {
					if t.contract {
						continue
					}
					h.parent[key] = base
				}
				h.children[base.key] = append(h.children[base.key], child)
			}
		}
	}
	return h
}

// CSharpImplementationInputs follows base lists in both directions. The
// initial name scan already contains direct mentions, including using aliases.
// A single scan can miss derived classes and inherited implementations.
func (idx *Index) CSharpImplementationInputs(path string, at protocol.Position) []string {
	name := idx.LookupName(path, at)
	related := idx.RelatedFiles(path)
	needed := map[string]bool{}
	add := func(typ string) {
		if typ != "" && !csPredefined(typ) {
			needed[lookupName("csharp", typ)] = true
		}
	}
	for candidate, f := range idx.files {
		if f.cs == nil || !related(candidate) {
			continue
		}
		for key, typ := range f.cs.types {
			if len(typ.bases) > 0 {
				add(key)
				for _, base := range typ.bases {
					add(base)
				}
			}
		}
		for _, m := range f.cs.methods {
			if m.name == name {
				add(m.owner)
				add(m.result)
				for _, param := range m.parameters {
					add(param)
				}
			}
		}
	}
	delete(needed, name)
	return slices.Collect(maps.Keys(needed))
}

func csPredefined(name string) bool {
	switch name {
	case "void", "bool", "byte", "sbyte", "char", "decimal", "double", "float", "int", "uint", "long", "ulong", "short", "ushort", "string", "object", "nint", "nuint":
		return true
	}
	return false
}

func (idx *Index) csSignatureType(f *file, scope, name string) string {
	if csPredefined(name) {
		return name
	}
	return idx.csFindOwner(f, scope, name).key
}

func (idx *Index) csSameSignature(a *file, x *csMethod, b *file, y *csMethod) bool {
	if x.generic != y.generic || x.modes != y.modes || len(x.parameters) != len(y.parameters) {
		return false
	}
	same := func(left, right string) bool {
		key := idx.csSignatureType(a, x.owner, left)
		return key != "" && key == idx.csSignatureType(b, y.owner, right)
	}
	if !same(x.result, y.result) {
		return false
	}
	for i, typ := range x.parameters {
		if !same(typ, y.parameters[i]) {
			return false
		}
	}
	return true
}

// Prefer a qualified explicit implementation over a matching public member.
// An ambiguous match blocks both the current type and a fallback to its base.
func (idx *Index) csMatchingMethod(source *file, target *csMethod, owner csOwnerInfo, contract bool) (*csMethod, bool) {
	f := idx.files[protocol.FilePath(owner.location.URI)]
	var match *csMethod
	var ambiguous bool
	for i := range f.cs.methods {
		m := &f.cs.methods[i]
		if m.owner != owner.key || m.name != target.name {
			continue
		}
		if m.explicit && (!contract || idx.csFindOwner(f, owner.key, m.qualification).key != target.owner) {
			continue
		}
		if !idx.csSameSignature(source, target, f, m) {
			continue
		}
		if match == nil || m.explicit && !match.explicit {
			match, ambiguous = m, false
		} else if match.explicit == m.explicit {
			ambiguous = true
		}
	}
	if match == nil {
		return nil, false
	}
	if ambiguous || !match.dispatchable {
		return nil, true
	}
	return match, true
}

func (idx *Index) CSharpImplementations(ctx context.Context, uri string, at protocol.Position) []protocol.Location {
	empty := []protocol.Location{}
	path := protocol.FilePath(uri)
	f := idx.files[path]
	r, ok := f.refAt(at)
	if !ok || f.cs == nil {
		return empty
	}
	source, span, method := idx.csNavigationTarget(f, r)
	if source == nil {
		return empty
	}
	var start csOwnerInfo
	if method == nil {
		start = idx.csTypeAt(source, span)
	} else {
		start, _ = idx.csDeclared(idx.root(source.dir), method.owner)
		if !method.dispatchable || !start.typ.contract && !method.virtual && !method.override && !method.abstract {
			return empty
		}
	}
	if start.location.URI == "" {
		return empty
	}
	h := idx.csHierarchy(ctx, path)
	hits := map[protocol.Location]bool{}
	queue := []csOwnerInfo{start}
	visited := map[string]bool{}
	for len(queue) > 0 {
		if ctx != nil && ctx.Err() != nil {
			return empty
		}
		base := queue[0]
		queue = queue[1:]
		if visited[base.key] {
			continue
		}
		visited[base.key] = true
		for _, child := range h.children[base.key] {
			if child.key == start.key {
				continue
			}
			if method == nil || child.typ.contract {
				if method == nil && !child.typ.contract && !child.typ.abstract {
					hits[child.location] = true
				}
				queue = append(queue, child)
				continue
			}
			// A class introducing an interface can inherit its implementation.
			// After that point only an override can replace the selected slot.
			owner := child
			seen := map[string]bool{}
			for owner.key != "" && !seen[owner.key] {
				seen[owner.key] = true
				m, declared := idx.csMatchingMethod(source, method, owner, base.typ.contract)
				if declared {
					if m != nil && (base.typ.contract || m.override) {
						if !m.abstract {
							hits[protocol.Location{URI: owner.location.URI, Range: m.span}] = true
						}
						if m.virtual || m.abstract || m.override {
							queue = append(queue, child)
						}
					}
					break
				}
				if !base.typ.contract {
					queue = append(queue, child)
					break
				}
				owner = h.parent[owner.key]
			}
		}
	}
	out := slices.Collect(maps.Keys(hits))
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	if len(out) == 0 {
		return empty
	}
	return out
}
