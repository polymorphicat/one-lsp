package lexical

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const (
	swiftInternal = "\x00swiftInternal."
	swiftType     = "\x00swiftType."
	swiftOwner    = "\x00swiftOwner."
)

// SwiftPM's default layout identifies both a package and a target. Derive
// these at lookup time so an attached cache entry never embeds a source path.
type swiftTarget struct {
	pkg, name string
	tests     bool
}

func swiftTargetOf(dir string) swiftTarget {
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return swiftTarget{}
		}
		switch filepath.Base(parent) {
		case "Sources", "Tests":
			return swiftTarget{filepath.Dir(parent), filepath.Base(dir), filepath.Base(parent) == "Tests"}
		}
		dir = parent
	}
}

func (idx *Index) swiftDefinition(f *file, key string) protocol.Location {
	from := swiftTargetOf(f.dir)
	root := idx.root(f.dir)
	inMember := strings.HasPrefix(key, swiftOwner)
	if inMember {
		// An extension or the original type can introduce a closer
		// declaration in another file. Do not fall through to a free function.
		dot := strings.LastIndexByte(key, '.')
		owner := strings.TrimPrefix(key[:dot], swiftOwner)
		files := idx.qualified[key[:dot]]
		key = key[dot+1:]
		for _, dep := range files {
			if dep != f && (from.pkg == "" || swiftTargetOf(dep.dir) != from || idx.root(dep.dir) != root) {
				continue
			}
			for _, group := range dep.members {
				if group.container == owner && slices.ContainsFunc(group.items, func(sym symbol) bool { return sym.name == key }) {
					return protocol.Location{}
				}
			}
		}
	}
	key, typed := strings.CutPrefix(key, swiftType)
	module, name, explicit := strings.Cut(key, ".")
	var found protocol.Location
	if !explicit {
		name = key
		// Include the file's own declaration, even if it is private. A
		// function still needs to be unique among visible overloads.
		for _, sym := range f.outline {
			if sym.name == name && (typed && swiftNominal(sym.kind) || !typed && sym.kind == 12) {
				if found.URI != "" {
					return protocol.Location{}
				}
				found = protocol.Location{URI: f.uri, Range: sym.span}
			}
		}
		if typed && found.URI != "" {
			return found
		}
	}
	if from.pkg == "" || root == "" && len(idx.roots) != 0 {
		return found
	}
	for _, candidate := range []string{name, swiftInternal + name} {
		for _, dep := range idx.qualified[candidate] {
			if dep == f || dep.lang != "swift" || idx.root(dep.dir) != root {
				continue
			}
			to := swiftTargetOf(dep.dir)
			if to.pkg != from.pkg || explicit && module != to.name {
				continue
			}
			if to != from {
				if candidate != name || to.tests || (!slices.Contains(f.spaces, to.name) && !slices.Contains(f.spaces, to.name+"."+name)) {
					continue
				}
			} else if explicit {
				continue
			}
			t, ok := dep.exports[candidate]
			if !ok || t.module != "" || found.URI != "" {
				return protocol.Location{}
			}
			if typed && !dep.swiftSymbol(t.span, swiftNominal) {
				return protocol.Location{}
			}
			if inMember && !dep.swiftSymbol(t.span, func(kind int) bool { return kind == 12 }) {
				return protocol.Location{}
			}
			found = protocol.Location{URI: dep.uri, Range: t.span}
		}
	}
	return found
}

func swiftNominal(kind int) bool {
	return kind == 5 || kind == 10 || kind == 11 || kind == 23 || kind == 26
}

func (f *file) swiftSymbol(span protocol.Range, accept func(int) bool) bool {
	for _, sym := range f.outline {
		if sym.span == span {
			return accept(sym.kind)
		}
	}
	for _, group := range f.members {
		for _, sym := range group.items {
			if sym.span == span {
				return accept(sym.kind)
			}
		}
	}
	return false
}

// SwiftNavigation follows an explicit type annotation or a concrete function
// body. A cold session may have loaded only the local declaration so far.
func (idx *Index) SwiftNavigation(uri string, at protocol.Position, implementation bool, supply func(string)) []protocol.Location {
	path := protocol.FilePath(uri)
	if f := idx.files[path]; f == nil || f.lang != "swift" {
		return nil
	}
	if supply != nil && idx.ScopeAt(path, at) == Namespace {
		supply(idx.LookupName(path, at))
	}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	def := defs[0]
	f := idx.files[protocol.FilePath(def.URI)]
	if f == nil {
		return nil
	}
	if implementation {
		if f.swiftSymbol(def.Range, func(kind int) bool { return kind == 12 || kind == 6 }) {
			return defs
		}
		return nil
	}
	if f.swiftSymbol(def.Range, swiftNominal) {
		return defs
	}
	for _, r := range f.refs {
		t := r.target
		if t.module == qualified && t.span == def.Range && strings.HasPrefix(t.name, swiftType) {
			if supply != nil {
				supply(lookupName("swift", t.name))
			}
			if loc := idx.swiftDefinition(f, t.name); loc.URI != "" {
				return []protocol.Location{loc}
			}
			return nil
		}
	}
	return nil
}
