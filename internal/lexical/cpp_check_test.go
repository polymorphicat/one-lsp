package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCPPArgumentPointers(t *testing.T) {
	const caller = "file:///repo/run.cpp"
	const header = "file:///repo/api.hpp"
	const src = `#include "api.hpp"
int run(const char *input) {
    const char *label = "wide";
    /*😀*/ resize(2, label);
    return resize(3, input);
}`
	idx := New("/repo")
	if err := idx.Update(caller, []byte(src)); err != nil {
		t.Fatal(err)
	}
	check := func(decl string) []protocol.Diagnostic {
		t.Helper()
		if err := idx.Update(header, []byte(decl)); err != nil {
			t.Fatal(err)
		}
		return idx.NativeTypeProblems(t.Context(), caller, []byte(src), func(path string) []byte {
			if protocol.FileURI(path) != header {
				t.Fatalf("unexpected read %s", path)
			}
			return []byte(decl)
		})
	}
	got := check("int resize(int width, unsigned long height);")
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	for i, name := range []string{"label", "input"} {
		before, _, _ := strings.Cut(src, name+");")
		expected := protocol.Range{Start: renamePosition(before), End: renamePosition(before + name)}
		d := got[i]
		if d.Range != expected || d.Code != "native.argument" || d.Message != "Argument 2 expects unsigned long, found pointer" {
			t.Errorf("unexpected diagnostic %+v, want %v", d, expected)
		}
	}
	if d := check("int resize(int, const char *); int resize(int, int);"); len(d) != 0 {
		t.Errorf("ambiguous header overload: %v", d)
	}
	for _, typ := range []string{"bool", "const void *", "const char *", "Text"} {
		if d := check("struct Text { Text(const char*); }; int resize(int, " + typ + ");"); len(d) != 0 {
			t.Errorf("allowed conversion to %s: %v", typ, d)
		}
	}
}

func TestCPPArgumentUncertainCalls(t *testing.T) {
	const uri = "file:///repo/run.cpp"
	for _, src := range []string{
		`void draw(const char*); void draw(int); void f(char* p){draw(p); draw("ok");}`,
		`void draw(int);
#define draw(arg) ((void)sizeof(arg))
void f(char* p){draw(p);}`,
		`void draw(int);
#define QUOTE(x) #x
void f(char* p){QUOTE(draw(p));}`,
		`void draw(int); void f(const char *p){
#define p 10
draw(p);
}`,
		`void draw(int); void f(char* p){auto f = [p=1](){draw(p);};}`,
		`namespace api { struct Item {}; void draw(Item*); }
void draw(int); void f(api::Item* p){draw(p);}`,
		`struct Screen { void draw(char*); void draw(int); void run(char* p){ draw(p); } };`,
		`void draw(int); void f(char* p){ { int p=60; draw(p); } }`,
		`void draw(int); void f(double p){draw(p); {const char* p = ""; draw(*p);}}`,
		`void draw(int); void f(){int i=1; int *p=&i; draw(i); draw(*p); draw(0);}`,
	} {
		idx := New("/repo")
		if err := idx.Update(uri, []byte(src)); err != nil || idx.Partial(uri) {
			t.Fatalf("invalid test input %q: %v", src, err)
		}
		if got := idx.NativeTypeProblems(t.Context(), uri, []byte(src), nil); len(got) > 0 {
			t.Errorf("unexpected diagnostics for %q: %v", src, got)
		}
	}
}

func TestCPPArgumentLocalTargetWithIncludedAlternatives(t *testing.T) {
	const caller = "file:///repo/run.cpp"
	const header = "file:///repo/api.hpp"
	const source = `void draw(int);
#include "api.hpp"
void run() {
    int count = 1;
    int *cursor = &count;
    draw(cursor);
}`
	idx := New("/repo")
	if err := idx.Update(caller, []byte(source)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		header string
		want   int
	}{
		{"void process(int*);", 1},
		{"void draw(int*);", 0},
		{"#define draw(x) process(x)\nvoid process(int*);", 0},
	} {
		if err := idx.Update(header, []byte(tc.header)); err != nil {
			t.Fatal(err)
		}
		got := idx.NativeTypeProblems(t.Context(), caller, []byte(source), func(string) []byte { return []byte(tc.header) })
		if len(got) != tc.want || len(got) > 0 && got[0].Message != "Argument 1 expects int, found pointer" {
			t.Errorf("header %q: %v", tc.header, got)
		}
	}
}
