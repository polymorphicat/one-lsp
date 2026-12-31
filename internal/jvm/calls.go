package jvm

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/rpc"
)

// Call edges are derived on request so changing a receiver's type does not
// require rebuilding a second graph or rewriting callers in other files.
func (s *symbol) callable() bool { return s.kind == method || s.kind == function }
func (s *symbol) item() CallItem {
	return CallItem{Name: s.name, Kind: s.kind, Detail: s.owner, URI: s.file.uri, Range: s.extent, Selection: s.selection}
}

func (idx *Index) PrepareCalls(uri string, p Position) []CallItem {
	_, targets := idx.target(uri, p)
	items := []CallItem{}
	for _, s := range targets {
		if s.callable() {
			items = append(items, s.item())
		}
	}
	return items
}

func (f *file) caller(p Position) *symbol {
	for i := len(f.symbols) - 1; i >= 0; i-- {
		s := f.symbols[i]
		if s.callable() && s.extent.Contains(p) {
			return s
		}
	}
	return nil
}

func (idx *Index) Calls(item CallItem, incoming bool) []Call {
	out := []Call{}
	r, _ := idx.target(item.URI, item.Selection.Start)
	if r == nil || r.decl == nil || !r.decl.callable() || item.Name != r.decl.name {
		return out
	}
	fn := r.decl
	groups := map[*symbol]int{}
	add := func(s *symbol, site Range) {
		i, ok := groups[s]
		if !ok {
			i = len(out)
			groups[s] = i
			target := s.item()
			if incoming {
				out = append(out, Call{From: &target})
			} else {
				out = append(out, Call{To: &target})
			}
		}
		out[i].Ranges = append(out[i].Ranges, site)
	}
	if incoming {
		for _, loc := range idx.References(item.URI, item.Selection.Start, false) {
			f := idx.files[loc.URI]
			// Import paths are references, but have no call expression.
			use := f.at(loc.Range.Start)
			if use == nil || (use.arity() < 0 && use.name == fn.name) {
				continue
			}
			if caller := f.caller(loc.Range.Start); caller != nil {
				add(caller, loc.Range)
			}
		}
	} else {
		for _, use := range fn.file.refs {
			if use.decl != nil || !fn.extent.Contains(use.span.Start) || fn.file.caller(use.span.Start) != fn {
				continue
			}
			for _, s := range idx.resolve(fn.file, use, 0) {
				if s.callable() && (use.arity() >= 0 || use.name != s.name) {
					add(s, use.span)
				}
			}
		}
	}
	return out
}

// Reuse normalized Spring routes and real syntax nodes. Text in strings and
// comments cannot introduce fake call expressions or handler declarations.
func (idx *Index) RPCFile(uri string) rpc.File {
	f := idx.files[uri]
	if f == nil {
		return rpc.File{}
	}
	out := rpc.File{Notes: f.notes}
	for _, s := range f.symbols {
		if !s.callable() {
			continue
		}
		if len(f.notes) > 0 {
			out.Functions = append(out.Functions, s.item())
		}
		if s.spring != nil {
			for _, route := range s.spring.routes {
				if out.Routes == nil {
					out.Routes = map[string][]CallItem{}
				}
				out.Routes[route] = append(out.Routes[route], s.item())
			}
		}
	}
	if len(f.notes) > 0 {
		for _, r := range f.refs {
			if r.decl == nil && r.arity() >= 0 {
				out.Calls = append(out.Calls, r.rpcSite())
			}
		}
	}
	return out
}
func (r *reference) rpcSite() rpc.Site {
	site := rpc.Site{Range: r.span, Name: r.name}
	parts := []string{r.name}
	for cur := r; cur.qualified; cur = cur.receiver {
		if cur.receiver == nil || cur.receiver.arity() >= 0 {
			return site
		}
		parts = append(parts, cur.receiver.name)
	}
	slices.Reverse(parts)
	site.Qualified = strings.Join(parts, ".")
	return site
}

// Use source declaration names, excluding synthesized getters, facade aliases
// and archive signatures. f.caller excludes nested local functions.
func (idx *Index) RPCDeclarations(names map[string]bool, visit func(rpc.Declaration)) {
	for path, calls := range names {
		owner, name := split(path)
		for _, s := range idx.members[owner][name] {
			if !s.callable() || s.path() != path || s.file.archive != "" {
				continue
			}
			d := rpc.Declaration{Item: s.item(), Arity: len(s.params)}
			if calls {
				for _, r := range s.file.refs {
					if r.decl == nil && r.arity() >= 0 && s.extent.Contains(r.span.Start) && s.file.caller(r.span.Start) == s {
						d.Calls = append(d.Calls, r.rpcSite())
					}
				}
			}
			visit(d)
		}
	}
}
