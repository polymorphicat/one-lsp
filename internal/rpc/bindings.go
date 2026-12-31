package rpc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const bindingFile = ".one-lsp/rpc-bindings.json"

// Source looks up exact, source-level declaration names in an existing index.
// Only callers need their call expressions extracted. The graph keeps neither
// syntax trees nor a second index of all calls in the workspace.
type Source interface {
	RPCDeclarations(names map[string]bool, visit func(Declaration))
}

type Declaration struct {
	Item  protocol.CallItem
	Arity int
	Calls []Site
}

func Qualified(item protocol.CallItem) string {
	if item.Detail == "" {
		return item.Name
	}
	return item.Detail + "." + item.Name
}

// Selectors are relative to a service. File and declaration arity are
// optional refinements, never a fallback to a line or occurrence number.
type Selector struct {
	Service string `json:"service"`
	File    string `json:"file,omitempty"`
	Arity   *int   `json:"arity,omitempty"`
}
type CallRule struct {
	Selector
	Caller    string `json:"caller"`
	Call      string `json:"call"`
	Operation string `json:"operation"`
	Via       string `json:"via"`
}
type HandlerRule struct {
	Selector
	Handler   string `json:"handler"`
	Operation string `json:"operation"`
}

type binding struct {
	service                                  *service
	name, file, operation, call, via, origin string
	arity                                    *int
}

func strictJSON(data []byte, value any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("unexpected trailing data")
	}
	return nil
}

// Avoid echoing JSON values (including endpoints) into hover and logs.
func (p *project) readBindings(root string) {
	data, err := localFile(root, filepath.FromSlash(bindingFile))
	if os.IsNotExist(err) {
		return
	}
	problem := func(at, why string) {
		p.bindingIssues = append(p.bindingIssues, at+": "+why)
	}
	if err != nil {
		problem(bindingFile, "cannot read local file")
		return
	}
	if p.Version == 0 {
		problem(bindingFile, "configure services in .one-lsp/rpc.json first")
		return
	}
	var doc struct {
		Version  int               `json:"version"`
		Calls    []json.RawMessage `json:"calls"`
		Handlers []json.RawMessage `json:"handlers"`
	}
	if strictJSON(data, &doc) != nil || doc.Version != 1 || (doc.Calls == nil && doc.Handlers == nil) {
		problem(bindingFile, "expected version 1 with calls or handlers")
		return
	}
	services := make(map[string]*service)
	for _, s := range p.Services {
		services[s.id()] = s
	}
	add := func(sel Selector, b binding) {
		s := services[sel.Service]
		parts := strings.Fields("operation " + b.operation)
		if s == nil {
			problem(b.origin, "unknown service, use namespace/name from rpc.json")
			return
		}
		if !symbolName.MatchString(b.name) || (sel.Arity != nil && *sel.Arity < 0) {
			problem(b.origin, "expected a qualified declaration name and optional non-negative arity")
			return
		}
		if len(parts) != 3 || operation(parts) == "" {
			problem(b.origin, "expected an HTTP verb and path or grpc /package.Service/Method")
			return
		}
		if sel.File != "" {
			path := filepath.FromSlash(sel.File)
			if !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.Contains(sel.File, "\\") {
				problem(b.origin, "file must be a clean path relative to the service root")
				return
			}
			b.file = filepath.Join(s.Root, path)
		}
		b.operation, b.service, b.arity = operation(parts), s, sel.Arity
		p.bindings = append(p.bindings, b)
	}
	for i, raw := range doc.Calls {
		at := fmt.Sprintf("%s#calls[%d]", bindingFile, i)
		var rule CallRule
		if strictJSON(raw, &rule) != nil || !symbolName.MatchString(rule.Call) || !validVia(rule.Via) {
			problem(at, "expected service, caller, call, operation and via")
			continue
		}
		add(rule.Selector, binding{origin: at, name: rule.Caller, call: rule.Call, operation: rule.Operation, via: rule.Via})
	}
	for i, raw := range doc.Handlers {
		at := fmt.Sprintf("%s#handlers[%d]", bindingFile, i)
		var rule HandlerRule
		if strictJSON(raw, &rule) != nil {
			problem(at, "expected service, handler and operation")
			continue
		}
		add(rule.Selector, binding{origin: at, name: rule.Handler, operation: rule.Operation})
	}
}

func validVia(via string) bool {
	if name, ok := strings.CutPrefix(via, "env:"); ok {
		return variable.MatchString(name)
	}
	if id, ok := strings.CutPrefix(via, "service:"); ok {
		ns, name, ok := strings.Cut(id, "/")
		return ok && label.MatchString(ns) && label.MatchString(name)
	}
	_, ok := endpoint(via)
	return ok && strings.TrimSpace(via) == via
}

var symbolName = regexp.MustCompile(`^[\pL_$][\pL\pN_$]*(\.[\pL_$][\pL\pN_$]*)*$`)

// Bind only after independently proving uniqueness of the enclosing function
// and the call. Adding another overload must never silently retarget a rule.
func (b binding) selectDeclaration(candidates []Declaration) (*Declaration, string) {
	var found *Declaration
	for i := range candidates {
		d := &candidates[i]
		if b.file != "" && b.file != protocol.FilePath(d.Item.URI) || b.arity != nil && *b.arity != d.Arity {
			continue
		}
		if found != nil {
			return nil, "ambiguous declaration " + b.name + ", specify file or arity"
		}
		found = d
	}
	if found == nil {
		return nil, "no matching declaration " + b.name + " in " + b.service.id()
	}
	return found, ""
}
func (b binding) selectSite(d *Declaration) (protocol.Range, string) {
	var hit *Site
	for i := range d.Calls {
		site := &d.Calls[i]
		if b.call != site.Name && b.call != site.Qualified {
			continue
		}
		if hit != nil {
			return protocol.Range{}, "ambiguous call " + b.call + " in " + b.name + ", qualify the receiver or use an inline annotation"
		}
		hit = site
	}
	if hit == nil {
		return protocol.Range{}, "no matching call " + b.call + " in " + b.name
	}
	return hit.Range, ""
}

type symbolKey struct {
	service *service
	name    string
}
type query map[symbolKey]bool

func (q query) add(r binding) {
	key := symbolKey{r.service, r.name}
	q[key] = q[key] || r.call != ""
}

func (g *Graph) declarations(q query) map[symbolKey][]Declaration {
	names := map[string]bool{}
	selected := map[symbolKey][]Declaration{}
	if len(q) == 0 {
		return selected
	}
	for k, wantCalls := range q {
		names[k.name] = names[k.name] || wantCalls
	}
	for _, source := range g.sources {
		source.RPCDeclarations(names, func(d Declaration) {
			path := protocol.FilePath(d.Item.URI)
			p := g.project(path)
			if p == nil || p.issue != "" {
				return
			}
			k := symbolKey{p.owner(path), Qualified(d.Item)}
			if _, ok := q[k]; ok {
				selected[k] = append(selected[k], d)
			}
		})
	}
	return selected
}

func (b *builder) external(g *Graph) {
	q := query{}
	for _, p := range g.roots {
		for _, r := range p.bindings {
			q.add(r)
		}
	}
	selected := g.declarations(q)
	for root, p := range g.roots {
		for _, r := range p.bindings {
			d, issue := r.selectDeclaration(selected[symbolKey{r.service, r.name}])
			if issue == "" && r.call == "" {
				b.serve(r.service, r.operation, d.Item, r.origin)
				continue
			}
			var site protocol.Range
			if issue == "" {
				site, issue = r.selectSite(d)
			}
			if issue != "" {
				b.report.Issues = append(b.report.Issues, root+": "+r.origin+": "+issue)
				continue
			}
			l := Link{Source: "external", Bindings: []string{r.origin}, URI: d.Item.URI, Range: site, Site: site, Operation: r.operation, Caller: &d.Item}
			b.call(p, r.service, l, r.via)
		}
	}
}
