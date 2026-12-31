package rpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type declarations []Declaration

func (ds declarations) RPCDeclarations(names map[string]bool, visit func(Declaration)) {
	for _, d := range ds {
		if _, ok := names[Qualified(d.Item)]; ok {
			visit(d)
		}
	}
}

const topology = `{"version":1,"services":[{"name":"a","root":"a","env":{"B":"private.example.net"}},{"name":"b","root":"b","aliases":["private.example.net"]}]}`
const rules = `{"version":1,
	"calls":[{"service":"default/a","caller":"api.Run","call":"client.get","operation":"GET /orders/7","via":"env:B"}],
	"handlers":[{"service":"default/b","handler":"web.Controller.handle","operation":"ANY /orders/{id}"}]}`

func declaration(root, path, name string, arity int) Declaration {
	owner, fn := name[:strings.LastIndexByte(name, '.')], name[strings.LastIndexByte(name, '.')+1:]
	return Declaration{Item: protocol.CallItem{URI: protocol.FileURI(filepath.Join(root, path)), Name: fn, Detail: owner, Selection: span(uint32(arity))}, Arity: arity}
}

func TestExternalMultiRootAndTemplate(t *testing.T) {
	var ds declarations
	roots := []string{t.TempDir(), t.TempDir()}
	for _, root := range roots {
		write(t, root, ".one-lsp/rpc.json", topology)
		write(t, root, bindingFile, rules)
		client := declaration(root, "a/client.go", "api.Run", 1)
		client.Calls = []Site{{Name: "get", Qualified: "client.get", Range: span(3)}}
		ds = append(ds, client, declaration(root, "b/Controller.kt", "web.Controller.handle", 2))
	}
	g := New(nil, ds)
	for _, root := range roots {
		g.Root(root)
	}
	report := g.Report()
	if len(report.Issues) != 0 || len(report.Links) != 2 {
		t.Fatal(report)
	}
	for _, l := range report.Links {
		if l.Handler == nil || len(l.Bindings) != 2 || !strings.Contains(l.Bindings[1], "handlers[0]") ||
			g.project(protocol.FilePath(l.URI)) != g.project(protocol.FilePath(l.Handler.URI)) {
			t.Fatal(l)
		}
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "private.example.net") {
		t.Fatal("leaked configured address")
	}
	path := write(t, roots[0], bindingFile, strings.Replace(rules, "client.get", "client.fetch", 1))
	if !g.Changed(path) || len(g.Report().Links) != 1 || len(g.Report().Issues) != 1 {
		t.Fatal(g.Report())
	}
	if !strings.HasPrefix(g.Report().Issues[0], roots[0]) {
		t.Fatal(g.Report())
	}
}
func TestSelectorsAndPreview(t *testing.T) {
	root := t.TempDir()
	fn := declaration(root, "a/one/client.go", "api.Run", 1)
	other := declaration(root, "a/two/client.go", "api.Run", 1)
	overload := declaration(root, "a/one/client.go", "api.Run", 2)
	d := draft{function: fn.Item, binding: binding{name: "api.Run", service: &service{Namespace: "default", Name: "a", Root: filepath.Join(root, "a")}}}
	for _, tc := range []struct {
		list             []Declaration
		file             string
		arity, ambiguous bool
	}{
		{[]Declaration{fn}, "", false, false},
		{[]Declaration{fn, other}, "one/client.go", false, false},
		{[]Declaration{fn, overload}, "", true, false},
		{[]Declaration{fn, overload, other}, "one/client.go", true, false},
		{[]Declaration{fn, fn}, "", false, true},
	} {
		sel, issue := d.selector(tc.list)
		if (issue != "") != tc.ambiguous || issue == "" && (sel.File != tc.file || (sel.Arity != nil) != tc.arity || tc.arity && *sel.Arity != 1) {
			t.Fatalf("selector %#v, issue %q", sel, issue)
		}
	}
}
func TestInvalidExternalRules(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".one-lsp/rpc.json", topology)
	g := New(nil)
	g.Root(root)
	for _, input := range []string{
		rules + "{}",
		strings.Replace(rules, "env:B", "https://secret:password@example.org", 1),
		strings.Replace(rules, "default/a", "unknown/a", 1),
		strings.Replace(rules, `"call":`, `"line":7,"call":`, 1),
		strings.Replace(rules, `"call":`, `"file":"../b/client.go","call":`, 1),
		strings.Replace(rules, `"call":`, `"arity":-1,"call":`, 1),
	} {
		path := write(t, root, bindingFile, input)
		if !g.Changed(path) || len(g.Report().Issues) == 0 {
			t.Fatal("accepted invalid rule", input)
		}
		if strings.Contains(strings.Join(g.Report().Issues, " "), "password") {
			t.Fatal("echoed invalid endpoint")
		}
		if len(g.roots[root].bindings) > 1 {
			t.Fatal("bad rule retained", input)
		}
	}
}
func TestSymlinkedExternalFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".one-lsp/rpc.json", topology)
	path := write(t, t.TempDir(), "rules.json", rules)
	if err := os.Symlink(path, filepath.Join(root, bindingFile)); err != nil {
		t.Skip(err)
	}
	g := New(nil)
	g.Root(root)
	if len(g.Report().Issues) != 1 || g.hasBindings {
		t.Fatal(g.Report())
	}
}
