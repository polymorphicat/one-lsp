package rpc

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type Bindings struct {
	Version  int           `json:"version"`
	Calls    []CallRule    `json:"calls"`
	Handlers []HandlerRule `json:"handlers"`
}

type Preview struct {
	Bindings Bindings `json:"bindings"`
	Issues   []string `json:"issues"`
}

type draft struct {
	binding
	function protocol.CallItem
	site     protocol.Range
}

// Preview returns only rules that can locate the exact original declaration
// and call. It never reads a resolved endpoint or writes a configuration file.
func (g *Graph) Preview(uri string) Preview {
	out := Preview{Bindings: Bindings{Version: 1, Calls: []CallRule{}, Handlers: []HandlerRule{}}, Issues: []string{}}
	project := g.project(protocol.FilePath(uri))
	if project == nil || project.Version != 1 || project.issue != "" {
		out.Issues = append(out.Issues, "check .one-lsp/rpc.json and manifests")
		return out
	}
	var files []string
	for uri, f := range g.files {
		if len(f.Notes) > 0 && g.project(protocol.FilePath(uri)) == project {
			files = append(files, uri)
		}
	}
	slices.Sort(files)
	q := query{}
	var drafts []draft
	for _, u := range files {
		f := g.files[u]
		service := project.owner(protocol.FilePath(u))
		for _, n := range f.Notes {
			at := fmt.Sprintf("%s:%d", u, n.Range.Start.Line+1)
			d, issue := fromNote(f, n)
			if service == nil {
				issue = "no configured service"
			}
			if issue != "" {
				out.Issues = append(out.Issues, at+": "+issue)
				continue
			}
			d.service, d.origin = service, at
			d.name = Qualified(d.function)
			q.add(d.binding)
			drafts = append(drafts, d)
		}
	}
	selected := g.declarations(q)
	for _, d := range drafts {
		sel, issue := d.selector(selected[symbolKey{d.service, d.name}])
		switch {
		case issue != "":
			out.Issues = append(out.Issues, d.origin+": "+issue)
		case d.call != "":
			out.Bindings.Calls = append(out.Bindings.Calls, CallRule{Selector: sel, Caller: d.name, Call: d.call, Operation: d.operation, Via: d.via})
		default:
			out.Bindings.Handlers = append(out.Bindings.Handlers, HandlerRule{Selector: sel, Handler: d.name, Operation: d.operation})
		}
	}
	return out
}

func fromNote(f File, n Note) (draft, string) {
	parts := strings.Fields(n.Text)
	d := draft{binding: binding{operation: operation(parts)}}
	if parts[0] == "one-lsp:serve" {
		fn, ok := annotatedHandler(f, n, parts)
		if !ok {
			return d, "expected one handler after one-lsp:serve"
		}
		d.function = fn
		return d, ""
	}
	l := Link{Operation: d.operation}
	if !validSite(f, n, &l, parts) {
		return d, l.Issue
	}
	if l.Caller == nil {
		return d, "expected a named enclosing function"
	}
	d.function, d.site, d.via = *l.Caller, l.Site, parts[4]
	if !validVia(d.via) {
		return d, "invalid via, expected a service, environment key or plain endpoint"
	}
	for _, site := range f.Calls {
		if site.Range == l.Site {
			d.call = site.Qualified
			if d.call == "" {
				d.call = site.Name
			}
			return d, ""
		}
	}
	return d, "missing call"
}

// Prefer a portable selector. Include a parameter count or file only when
// necessary, then round-trip through the same matching code as a loaded rule.
func (d draft) selector(candidates []Declaration) (Selector, string) {
	sel := Selector{Service: d.service.id()}
	if !symbolName.MatchString(d.name) || (d.call != "" && !symbolName.MatchString(d.call)) {
		return sel, "unsupported symbol name"
	}
	var original *Declaration
	for i := range candidates {
		if candidates[i].Item == d.function {
			original = &candidates[i]
			break
		}
	}
	if original == nil {
		return sel, "no matching source declaration, keep inline"
	}
	if len(candidates) > 1 {
		d.arity = &original.Arity
		if _, issue := d.selectDeclaration(candidates); issue != "" {
			d.file = protocol.FilePath(original.Item.URI)
			rel, err := filepath.Rel(d.service.Root, d.file)
			if err != nil || !filepath.IsLocal(rel) {
				return sel, "file outside service"
			}
			sel.File = filepath.ToSlash(rel)
			d.arity = nil
			if _, issue := d.selectDeclaration(candidates); issue != "" {
				d.arity = &original.Arity
			}
		}
		sel.Arity = d.arity
	}
	fn, issue := d.selectDeclaration(candidates)
	if issue != "" {
		return sel, issue
	}
	if fn.Item != d.function {
		return sel, "declaration moved, check the source"
	}
	if d.call != "" {
		site, issue := d.selectSite(fn)
		if issue != "" {
			return sel, issue
		}
		if site != d.site {
			return sel, "call moved, check the source"
		}
	}
	return sel, ""
}
