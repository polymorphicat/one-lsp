package lexical

import (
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

func (s cppScope) overrides(fn, base *cppFunction) bool {
	if base.unsupported || fn.unsupported || fn.owner == "" || fn.name != base.name ||
		fn.overrideKey == "" || fn.overrideKey != base.overrideKey {
		return false
	}
	return s.inherits(fn.record, protocol.Location{URI: base.loc.URI, Range: base.record})
}

// Resolve every hop in the declaring file, so a late include, an optional
// include, a different root or a different class with the same spelling
// cannot connect two unrelated methods.
func (s cppScope) inherits(child protocol.Range, target protocol.Location) bool {
	u := s.local
	for depth := 0; depth < 32; depth++ {
		owner := u.owners[child]
		at, ok := u.bases[child]
		if !ok || owner == "" || u.records[owner] != 1 {
			return false
		}
		parents := s.lookup.Definition(u.uri, at)
		if len(parents) != 1 {
			return false
		}
		if parents[0] == target {
			return true
		}
		u = nil
		for _, candidate := range s.units {
			if candidate.uri == parents[0].URI {
				u, child = candidate, parents[0].Range
				break
			}
		}
		if u == nil {
			return false
		}
	}
	return false
}

func (v *cppView) derivedRecords(target protocol.Location) []protocol.Location {
	f := v.files[protocol.FilePath(target.URI)]
	if f == nil || f.nativeDirectives == nil {
		return nil
	}
	u := v.load(f)
	if u == nil || u.owners[target.Range] == "" || u.records[u.owners[target.Range]] != 1 {
		return nil
	}
	return v.relatedUnits(target, false, func(s cppScope) []protocol.Location {
		var hits []protocol.Location
		for child := range s.local.bases {
			if s.inherits(child, target) {
				hits = append(hits, protocol.Location{URI: s.local.uri, Range: child})
			}
		}
		return hits
	})
}
