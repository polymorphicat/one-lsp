package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPRequestedSignaturesAndDispatch(t *testing.T) {
	const header = "file:///repo/lib.hpp"
	const caller = "file:///repo/run.cpp"
	const decl = `template<typename X> class Cell { X value; };
template<typename X> X get(const Cell<X>& in) { return in.value; }
int paint(double x) { return 1; }
int paint(int x) { return 2; }
#define BRUSH(z) paint(z)
class Tool { public: virtual int cost() const = 0; };
struct Pen : public Tool { int cost() const override {return 2;} };
struct Other { int cost() const {return 3;} };
struct Sub : Pen { int cost() const override {return 4;} };
struct Wrong : Tool { int cost(int price) const {return price;} }; `
	const src = `#include "lib.hpp"
int run(const Tool& tool) {
 auto n = get(Cell<double>{2.3});
 auto count = get(Cell<int>{3});
 /*😀*/ return paint(n) + BRUSH(5) + paint(count) + tool.cost();
}`
	files := map[string]string{header: decl, caller: src,
		"file:///repo/other.cpp":    "double paint(double x){return x;} int g(){return paint(3.5);}",
		"file:///outside/other.cpp": "#include \"../repo/lib.hpp\"\nint f(){return paint(5.0);}",
	}
	idx := New("/repo", "/outside")
	update := func(uri, text string) {
		files[uri] = text
		if err := idx.Update(uri, []byte(text)); err != nil || idx.Partial(uri) {
			t.Fatalf("parse %s: %v", uri, err)
		}
	}
	for uri, text := range files {
		update(uri, text)
	}
	read := func(path string) []byte { return []byte(files[protocol.FileURI(path)]) }
	at := func(uri, fragment string) protocol.Position {
		before, _, found := strings.Cut(files[uri], fragment)
		if !found {
			t.Fatal("missing " + fragment)
		}
		return renamePosition(before)
	}
	query := func(uri, fragment, method string) CPPResult {
		t.Helper()
		r, ok := idx.CPPQuery(t.Context(), uri, at(uri, fragment), "textDocument/"+method, false, read)
		if !ok {
			t.Fatalf("missed %s %s", method, fragment)
		}
		return r
	}
	check := func(uri, fragment, method, dst string, want ...string) {
		t.Helper()
		r := query(uri, fragment, method)
		if len(r.Locations) != len(want) {
			t.Fatalf("%s %s: %+v", method, fragment, r)
		}
		for _, site := range want {
			if !slices.ContainsFunc(r.Locations, func(l protocol.Location) bool { return l.URI == dst && l.Range.Start == at(dst, site) }) {
				t.Fatalf("missing %s %s -> %s: %v", method, fragment, site, r)
			}
		}
	}
	for _, typ := range []string{"double", "int"} {
		h := query(caller, "get(Cell<"+typ, "hover").Hover
		if h == nil || !strings.Contains(h.Contents, typ+" get<"+typ+">(const Cell<"+typ+">& in)") {
			t.Fatalf("template hover %+v", h)
		}
	}
	if h := query(caller, "BRUSH(", "hover").Hover; h == nil || h.Contents != "paint(5)" {
		t.Fatalf("macro hover %+v", h)
	}
	check(caller, "paint(n)", "definition", header, "paint(double")
	check(caller, "paint(count)", "definition", header, "paint(int")
	check(header, "paint(int", "references", caller, "paint(count)", "BRUSH(5)")
	check(header, "paint(double", "references", caller, "paint(n)")
	check(caller, "cost()", "definition", header, "cost() const = 0")
	check(header, "cost() const = 0", "implementation", header, "cost() const override {return 2", "cost() const override {return 4")
	rename := func(where, token, newName string, success bool) {
		t.Helper()
		old, _, sites, err := idx.RenameSites(t.Context(), where, at(where, token), newName, func(uri string) (string, error) { return files[uri], nil })
		if !success {
			if err == nil || len(sites) > 0 {
				t.Fatalf("unsafe rename accepted: %s -> %v", token, sites)
			}
			return
		}
		if err != nil || old != "paint" || len(sites) != 2 || sites[0].URI != header || sites[0].Range.Start != at(header, "paint(double") || sites[1].Range.Start != at(caller, "paint(n)") {
			t.Fatalf("wrong edits for %s: %v %v", token, sites, err)
		}
	}
	rename(caller, "paint(n)", "applyTone", true)
	rename(header, "paint(double", "applyTone", true)
	rename(caller, "paint(n)", "get", false)
	rename(header, "cost() const = 0", "price", false)
	rename(caller, "paint(count)", "applyTone", false)
	for _, extra := range []string{"int bad(){return paint(unknown);}", "auto ptr=&paint;", "int applyTone(double x);"} {
		update(caller, src+"\n"+extra)
		rename(header, "paint(double", "applyTone", false)
	}
	update(caller, strings.Replace(src, "double", "int", 1))
	check(caller, "paint(n)", "definition", header, "paint(int")
	check(header, "paint(double", "references", caller)
	update(header, strings.Replace(decl, "X get(", "double get(", 1))
	check(caller, "paint(n)", "definition", header, "paint(double")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, _ := idx.CPPQuery(ctx, caller, at(caller, "paint(n)"), "textDocument/definition", false, read); r.Resolved {
		t.Fatal("cancelled query resolved")
	}
}
