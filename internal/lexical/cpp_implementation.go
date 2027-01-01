package lexical

import (
	"context"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Retain the reference position, not a guessed namespace prefix. The
// actual owner is determined by the binding visible at each base clause.
func (u *cppUnit) collectBase(clause *ts.Node) {
	child := clause.Parent().ChildByFieldName("name")
	if child == nil || child.Kind() != "type_identifier" || clause.HasError() {
		return
	}
	var base *ts.Node
	for i := uint(0); i < clause.NamedChildCount(); i++ {
		part := clause.NamedChild(i)
		if part.Kind() == "access_specifier" || part.IsExtra() {
			continue
		}
		// Multiple or dependent bases need a more complete ambiguity model.
		if base != nil {
			return
		}
		for part != nil && part.Kind() == "qualified_identifier" {
			part = part.ChildByFieldName("name")
		}
		if part == nil || part.Kind() != "type_identifier" {
			return
		}
		base = part
	}
	if base != nil {
		u.bases[u.span(child)] = u.span(base).Start
	}
}

const maxOverrideCandidates = 64

// Resolve the selected class or method before loading its includers.
// Implementation lookup does not need to build every caller's overload
// set. A source file with a large unrelated include graph can still
// contribute a complete class declaration.
func (idx *Index) cppImplementations(ctx context.Context, uri string, at protocol.Position, read func(string) []byte, search CPPBodySearch) CPPResult {
	out := CPPResult{Locations: []protocol.Location{}}
	loc := idx.nativeDeclaration(ctx, uri, at, read)
	path := protocol.FilePath(loc.URI)
	f := idx.files[path]
	if loc.Range == (protocol.Range{}) || f == nil || f.nativeDirectives == nil {
		return out
	}
	// Free functions and nonvirtual methods have one separate body. Only
	// virtual methods and classes need an inheritance search.
	singleBody := func() CPPResult {
		caller := idx.files[protocol.FilePath(uri)]
		use, ok := caller.refAt(at)
		if !ok {
			use.span.Start = at
		} else if caller != f || use.span != loc.Range {
			call, called := caller.arity(use.span.Start)
			if use.target.module != included || !called || call.template {
				return out
			}
		}
		if body := idx.cppCallTarget(ctx, caller, use, loc, true, read, search); body.URI != "" && body != loc {
			out.Resolved = true
			out.Locations = append(out.Locations, body)
		}
		return out
	}
	if f.cppFreePrototype(loc) {
		return singleBody()
	}
	v := newCPPView(ctx, idx, read)
	v.hierarchy = true
	defer v.close()
	u := v.load(f)
	if u == nil {
		return out
	}
	var method *cppFunction
	target := loc
	if u.owners[loc.Range] == "" {
		for _, overloads := range u.funcs {
			for _, fn := range overloads {
				if fn.loc == loc && !fn.virtual && (fn.static || fn.declaredOnly) {
					return singleBody()
				}
				if fn.loc == loc && fn.virtual && !fn.unsupported && fn.overrideKey != "" {
					method, target.Range = fn, fn.record
				}
			}
		}
		if method == nil {
			return out
		}
	}
	if !u.indexedRecord(target.Range) || search != nil && !search(path, u.owners[target.Range], CPPDerivedClasses) {
		return out
	}
	out.Resolved = true
	declared := map[protocol.Location]bool{}
	var candidates []protocol.Location
	out.Locations = v.relatedUnits(target, false, func(f *file) []protocol.Location {
		if method != nil && len(candidates) <= maxOverrideCandidates && cppImplementation(protocol.FilePath(f.uri)) {
			for _, sym := range f.outline {
				if sym.kind == 12 && nativeNameMatches(sym.name, method.name) {
					candidates = append(candidates, protocol.Location{URI: f.uri, Range: sym.span})
					if len(candidates) > maxOverrideCandidates {
						break
					}
				}
			}
		}
		// Ordinary consumers cannot introduce an indexed derived class.
		if !slices.ContainsFunc(f.outline, func(sym symbol) bool { return sym.kind == 5 }) {
			return nil
		}
		unit := v.load(f)
		if unit == nil {
			return nil
		}
		var hits []protocol.Location
		if method == nil {
			for child := range unit.bases {
				if v.inherits(unit, child, target) {
					hits = append(hits, protocol.Location{URI: unit.uri, Range: child})
				}
			}
		} else {
			for _, fn := range unit.funcs[method.name] {
				if !fn.unsupported && fn.overrideKey == method.overrideKey && v.inherits(unit, fn.record, target) {
					hits = append(hits, fn.loc)
					if fn.declaredOnly {
						declared[fn.loc] = true
					}
				}
			}
		}
		return hits
	})
	if !v.incomplete && len(declared) > 0 && len(candidates) > 0 {
		out.Locations = v.overrideBodies(out.Locations, declared, candidates)
	}
	if v.incomplete || ctx != nil && ctx.Err() != nil {
		return CPPResult{Locations: []protocol.Location{}}
	}
	return out
}

// A declared override can have a separate body. Verify that navigating
// back from the body's complete qualified signature selects this exact
// header token. Retain the declaration on ambiguity or budget exhaustion.
func (v *cppView) overrideBodies(hits []protocol.Location, declared map[protocol.Location]bool, candidates []protocol.Location) []protocol.Location {
	if len(candidates) > maxOverrideCandidates {
		return hits
	}
	src := cppProjection{read: v.read, sources: map[*file][]byte{}, remaining: 4<<20 - v.bytes}
	for f, u := range v.units {
		src.sources[f] = u.src
	}
	read := func(path string) []byte {
		f := v.files[path]
		if f != nil {
			if data := src.source(f); data != nil {
				return data
			}
		}
		src.remaining = -1
		return nil
	}
	unique := make(map[protocol.Location]protocol.Location)
	for _, body := range candidates {
		if v.ctx != nil && v.ctx.Err() != nil {
			return nil
		}
		f := v.files[protocol.FilePath(body.URI)]
		decl := v.cppPrototype(v.ctx, f, body.Range.Start, read)
		if src.remaining < 0 {
			return hits
		}
		if declared[decl] {
			if _, duplicate := unique[decl]; duplicate {
				body = protocol.Location{}
			}
			unique[decl] = body
		}
	}
	for i, decl := range hits {
		if body := unique[decl]; body.URI != "" {
			hits[i] = body
		}
	}
	return sortedCPPLocations(hits)
}

// Recovered syntax must agree with the indexed declaration token.
func (u *cppUnit) indexedRecord(span protocol.Range) bool {
	owner := u.owners[span]
	r, ok := u.refAt(span.Start)
	return owner != "" && u.records[owner] == 1 && ok && r.target.module == "" && r.span == span && r.target.span == span
}

// Resolve every hop in the declaring file, so a late include, an optional
// include, a different root or a different class with the same spelling
// cannot connect two unrelated methods.
func (v *cppView) inherits(u *cppUnit, child protocol.Range, target protocol.Location) bool {
	for depth := 0; depth < 32; depth++ {
		at, ok := u.bases[child]
		if !ok || !u.indexedRecord(child) {
			return false
		}
		parents := v.Definition(u.uri, at)
		if len(parents) != 1 {
			return false
		}
		if parents[0] == target {
			return true
		}
		parent := v.files[protocol.FilePath(parents[0].URI)]
		if parent == nil {
			return false
		}
		u, child = v.load(parent), parents[0].Range
		if u == nil {
			return false
		}
	}
	return false
}
