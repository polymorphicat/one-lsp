package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A separate function head with defaults has no implementation of its own.
// Return each concrete clause of the selected function and arity.
func (idx *Index) ElixirImplementation(uri string, at protocol.Position) []protocol.Location {
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return nil
	}
	def := defs[0]
	f := idx.files[protocol.FilePath(def.URI)]
	if f == nil || f.lang != "elixir" {
		return nil
	}
	names := make(map[protocol.Range]bool)
	for _, r := range f.refs {
		if r.target.module == "" && r.target.span == def.Range {
			names[r.span] = true
		}
	}
	var bodies []protocol.Location
	for _, group := range f.members {
		for _, sym := range group.items {
			if sym.kind == 12 && names[sym.span] {
				bodies = append(bodies, protocol.Location{URI: f.uri, Range: sym.span})
			}
		}
	}
	return bodies
}

// The temporary completion scan needs one snapshot of sequential bindings.
// Its parent function scope is populated when the module scan finishes.
func (e elixirScanner) completion(n *ts.Node, owner string) {
	if e.pyCursor == nil || n == nil {
		return
	}
	span := e.span(n)
	if !span.Contains(*e.pyCursor) && span.End != *e.pyCursor {
		return
	}
	visible := &scope{parent: e.functions}
	if owner == "" {
		for _, env := range []*scope{e.vars, e.aliases} {
			for s := env; s != nil; s = s.parent {
				for key, t := range s.names {
					if _, exists := visible.names[key]; !exists && !strings.HasPrefix(key, "\x00") {
						visible.put(key, t)
					}
				}
			}
		}
	}
	e.use(n, visible, "\x00elixirCompletion", owner)
}

func (idx *Index) suggestElixir(f *file, u use, items *suggestions) {
	if u.member != "" {
		loc := idx.elixirDefinition(f, u.member)
		if loc.URI == "" {
			return
		}
		dep := idx.files[protocol.FilePath(loc.URI)]
		for key, t := range dep.exports {
			if sig, ok := strings.CutPrefix(key, u.member+"\x00"); ok && t.module == "" {
				name, _, _ := strings.Cut(sig, "/")
				items.add(name, u.member, 3)
			}
		}
		return
	}
	for name, t := range u.scope.names {
		switch t.module {
		case qualified:
			items.add(name, t.name, 9)
		case "":
			items.add(name, "local", 6)
		}
	}
	if functions := u.scope.parent; functions != nil {
		for key, t := range functions.names {
			if t.module == "" {
				name, _, _ := strings.Cut(key, "/")
				items.add(name, "local function", 3)
			}
		}
	}
}
