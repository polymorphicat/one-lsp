package rpc

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Engines supply real comments, callable declarations and call tokens.
// RPC metadata never participates in ordinary lexical name resolution.
type Note struct {
	Range protocol.Range
	Next  uint32
	Text  string
}
type Site struct {
	Range     protocol.Range
	Name      string
	Qualified string
}
type File struct {
	Notes     []Note
	Calls     []Site
	Functions []protocol.CallItem
	Routes    map[string][]protocol.CallItem
}

func Comment(span protocol.Range, text string, suffix []byte) (Note, bool) {
	if !strings.HasPrefix(text, "//") {
		return Note{}, false
	}
	text = strings.TrimSpace(strings.TrimPrefix(text, "//"))
	if !strings.HasPrefix(text, "one-lsp:rpc ") && !strings.HasPrefix(text, "one-lsp:serve ") {
		return Note{}, false
	}
	next := span.End.Line
	for len(suffix) > 0 {
		_, after, ok := bytes.Cut(suffix, []byte("\n"))
		if !ok {
			break
		}
		next++
		suffix = after
		line, _, _ := bytes.Cut(suffix, []byte("\n"))
		if len(bytes.TrimSpace(line)) != 0 {
			break
		}
	}
	return Note{span, next, text}, true
}

type Link struct {
	Source    string             `json:"source"`
	Bindings  []string           `json:"bindings,omitempty"`
	URI       string             `json:"uri"`
	Range     protocol.Range     `json:"range"`
	Site      protocol.Range     `json:"site"`
	Operation string             `json:"operation,omitempty"`
	From      string             `json:"from,omitempty"`
	To        string             `json:"to,omitempty"`
	Evidence  []string           `json:"evidence,omitempty"`
	Issue     string             `json:"issue,omitempty"`
	Caller    *protocol.CallItem `json:"caller,omitempty"`
	Handler   *protocol.CallItem `json:"handler,omitempty"`
}
type Report struct {
	Issues []string `json:"issues"`
	Links  []Link   `json:"links"`
}
type Graph struct {
	roots       map[string]*project
	files       map[string]File
	overrides   Environment
	report      *Report
	sources     []Source
	hasBindings bool
}

func New(overrides Environment, sources ...Source) *Graph {
	return &Graph{roots: map[string]*project{}, files: map[string]File{}, overrides: overrides, sources: sources}
}
func (g *Graph) Root(root string) {
	p := &project{paths: map[string]bool{filepath.Join(root, ".one-lsp", "rpc.json"): true}, overrides: g.overrides}
	p.paths[filepath.Join(root, filepath.FromSlash(bindingFile))] = true
	p.read(root)
	if p.issue == "" {
		p.readBindings(root)
	}
	g.roots[root] = p
	g.hasBindings = false
	for _, project := range g.roots {
		g.hasBindings = g.hasBindings || len(project.bindings) > 0
	}
	g.report = nil
}
func (g *Graph) Changed(path string) bool {
	changed := false
	for root, p := range g.roots {
		if p.paths[path] {
			g.Root(root)
			changed = true
		}
	}
	return changed
}
func (g *Graph) Update(uri string, f File) {
	if len(f.Notes)+len(f.Routes) == 0 {
		if _, ok := g.files[uri]; !ok {
			// External rules can refer to files with no inline annotations.
			if g.hasBindings && g.report != nil {
				path := protocol.FilePath(uri)
				if p := g.project(path); p != nil && len(p.bindings) > 0 && p.owner(path) != nil {
					g.report = nil
				}
			}
			return
		}
		delete(g.files, uri)
	} else {
		g.files[uri] = f
	}
	g.report = nil
}
func (g *Graph) project(path string) *project {
	var best string
	for root := range g.roots {
		if len(root) > len(best) && inside(root, path) {
			best = root
		}
	}
	return g.roots[best]
}

var grpcOperation = regexp.MustCompile(`^/[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*/[A-Za-z_][A-Za-z0-9_]*$`)

func operation(parts []string) string {
	if len(parts) < 3 || !strings.HasPrefix(parts[2], "/") {
		return ""
	}
	switch parts[1] {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "ANY":
		return parts[1] + " " + parts[2]
	case "grpc":
		if grpcOperation.MatchString(parts[2]) {
			return "grpc " + parts[2]
		}
	}
	return ""
}
func validSite(f File, n Note, l *Link, parts []string) bool {
	if l.Operation == "" || (len(parts) != 5 && (len(parts) != 7 || parts[5] != "at")) || parts[3] != "via" {
		l.Issue = "expected one-lsp:rpc <verb|grpc> /operation via <target> [at <call>]"
		return false
	}
	var sites []Site
	for _, s := range f.Calls {
		if s.Range.Start.Line == n.Next && (len(parts) == 5 || parts[6] == s.Name || parts[6] == s.Qualified) {
			sites = append(sites, s)
		}
	}
	if len(sites) != 1 {
		l.Issue = "expected one call on the next code line, use at <call> to disambiguate"
		return false
	}
	l.Site = sites[0].Range
	for _, fn := range f.Functions {
		if fn.Range.Contains(l.Site.Start) && (l.Caller == nil || l.Caller.Range.Contains(fn.Selection.Start)) {
			l.Caller = &fn
		}
	}
	return true
}

func annotatedHandler(f File, n Note, fields []string) (protocol.CallItem, bool) {
	var found protocol.CallItem
	if len(fields) != 3 || operation(fields) == "" {
		return found, false
	}
	for _, fn := range f.Functions {
		if fn.Range.Start.Line == n.Next {
			if found.Name != "" {
				return found, false
			}
			found = fn
		}
	}
	return found, found.Name != ""
}

type routes map[string][]protocol.CallItem

func (r routes) add(op string, fn protocol.CallItem) {
	if !slices.Contains(r[op], fn) {
		r[op] = append(r[op], fn)
	}
}

// Keep the matched route keys so a concrete path retains the provenance
// of its ANY or templated handler in the report.
func (r routes) patterns(op string) []string {
	if len(r[op]) > 0 {
		return []string{op}
	}
	verb, path, _ := strings.Cut(op, " ")
	if verb == "grpc" {
		return nil
	}
	if len(r["ANY "+path]) > 0 {
		return []string{"ANY " + path}
	}
	var out []string
	for key := range r {
		v, pattern, _ := strings.Cut(key, " ")
		if v != verb && v != "ANY" {
			continue
		}
		a, b := strings.Split(pattern, "/"), strings.Split(path, "/")
		if len(a) != len(b) {
			continue
		}
		match := true
		for i, seg := range a {
			if seg == b[i] {
				continue
			}
			if b[i] == "" || len(seg) < 3 || seg[0] != '{' || seg[len(seg)-1] != '}' || strings.Contains(seg, ":") {
				match = false
				break
			}
		}
		if match {
			out = append(out, key)
		}
	}
	return out
}

func (g *Graph) Current() bool { return g != nil && g.report != nil }

type pending struct {
	link    Link
	project *project
	caller  *service
	via     string
}

type builder struct {
	report       *Report
	entries      map[*service]routes
	handlerRules map[handlerKey][]string
	sites        map[protocol.Location]int
	calls        []pending
}

type handlerKey struct {
	service   *service
	operation string
}

func (b *builder) serve(s *service, op string, fn protocol.CallItem, origin string) {
	if b.entries[s] == nil {
		b.entries[s] = routes{}
	}
	b.entries[s].add(op, fn)
	if origin != "" {
		key := handlerKey{s, op}
		b.handlerRules[key] = append(b.handlerRules[key], origin)
	}
}

// Repeated descriptions of the same physical call coalesce. Never let map
// iteration order (or a later file) choose between conflicting contracts.
func (b *builder) call(p *project, s *service, l Link, via string) {
	key := protocol.Location{URI: l.URI, Range: l.Site}
	if i, ok := b.sites[key]; ok {
		prev := &b.calls[i]
		old := &prev.link
		old.Bindings = append(old.Bindings, l.Bindings...)
		if l.Source != old.Source {
			old.Source = "both"
		}
		if prev.via != via || old.Operation != l.Operation {
			old.Issue = "conflicting RPC bindings at this call, check operation and via"
		}
		return
	}
	l.From = s.id()
	b.sites[key] = len(b.calls)
	b.calls = append(b.calls, pending{l, p, s, via})
}

func (b *builder) inline(g *Graph) {
	for uri, f := range g.files {
		path := protocol.FilePath(uri)
		p := g.project(path)
		var s *service
		if p != nil && p.issue == "" {
			s = p.owner(path)
		}
		if s != nil {
			for op, items := range f.Routes {
				for _, fn := range items {
					b.serve(s, op, fn, "")
				}
			}
		}
		for _, n := range f.Notes {
			fields := strings.Fields(n.Text)
			op := operation(fields)
			if fields[0] == "one-lsp:serve" {
				if s == nil {
					b.report.Issues = append(b.report.Issues, fmt.Sprintf("%s:%d: handler has no configured service", uri, n.Range.Start.Line+1))
					continue
				}
				if fn, ok := annotatedHandler(f, n, fields); ok {
					b.serve(s, op, fn, "")
				} else {
					b.report.Issues = append(b.report.Issues, fmt.Sprintf("%s:%d: expected one-lsp:serve <verb|grpc> /operation followed by one handler", uri, n.Range.Start.Line+1))
				}
				continue
			}
			l := Link{Source: "inline", URI: uri, Range: n.Range, Site: n.Range, Operation: op}
			switch {
			case !validSite(f, n, &l, fields):
			case p == nil || p.Version == 0 || p.issue != "":
				l.Issue = "check .one-lsp/rpc.json and manifests"
			case s == nil:
				l.Issue = "caller is outside configured service roots"
			default:
				b.call(p, s, l, fields[4])
				continue
			}
			b.report.Links = append(b.report.Links, l)
		}
	}
}

func (b *builder) resolve(c pending) Link {
	l := c.link
	if l.Issue != "" {
		return l
	}
	target, evidence, issue := c.project.target(c.caller, c.via)
	l.Evidence, l.Issue = evidence, issue
	if target == nil {
		return l
	}
	l.To = target.id()
	var handlers []protocol.CallItem
	for _, key := range b.entries[target].patterns(l.Operation) {
		l.Bindings = append(l.Bindings, b.handlerRules[handlerKey{target, key}]...)
		for _, fn := range b.entries[target][key] {
			if !slices.Contains(handlers, fn) {
				handlers = append(handlers, fn)
			}
		}
	}
	switch len(handlers) {
	case 0:
		l.Issue = "no handler for this operation"
	case 1:
		l.Handler = &handlers[0]
	default:
		l.Issue = "ambiguous handler"
	}
	slices.Sort(l.Bindings)
	return l
}

func (g *Graph) Report() *Report {
	if g.report != nil {
		return g.report
	}
	report := &Report{Issues: []string{}, Links: []Link{}}
	b := builder{report: report, entries: map[*service]routes{}, handlerRules: map[handlerKey][]string{}, sites: map[protocol.Location]int{}}
	for root, p := range g.roots {
		if p.issue != "" {
			report.Issues = append(report.Issues, root+": "+p.issue)
		}
		for _, issue := range p.bindingIssues {
			report.Issues = append(report.Issues, root+": "+issue)
		}
	}
	b.inline(g)
	if g.hasBindings {
		b.external(g)
	}
	for _, c := range b.calls {
		report.Links = append(report.Links, b.resolve(c))
	}
	slices.Sort(report.Issues)
	slices.SortFunc(report.Links, func(a, b Link) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	g.report = report
	return report
}

// NeedsPeers avoids turning every automatic CodeLens request into a
// workspace-wide scan. RPC targets may live in a different language.
func (g *Graph) NeedsPeers(uri string) bool {
	if len(g.files[uri].Notes) != 0 {
		return true
	}
	if !g.hasBindings {
		return false
	}
	path := protocol.FilePath(uri)
	p := g.project(path)
	return p != nil && len(p.bindings) != 0 && p.owner(path) != nil
}

// CrossLanguage reports whether a caller in a different language can
// contribute to a reference or incoming-call query in this workspace.
func (g *Graph) CrossLanguage() bool {
	for _, p := range g.roots {
		if p.Version > 0 && p.issue == "" {
			return true
		}
	}
	return false
}
