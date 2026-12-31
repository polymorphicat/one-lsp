package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCArgumentTypes(t *testing.T) {
	const src = `#include "api.h"
int run(const char *name, unsigned count) {
    double value = 0;
    double *out = &value;
    /*😀*/ resize(1, name);
    read_value(out);
    read_value(&value);
    read_value("bad");
    copy_name(count);
    copy_name(23);
    return 0;
}`
	const header = "file:///repo/api.h"
	const caller = "file:///repo/run.c"
	idx := New("/repo")
	if err := idx.Update(caller, []byte(src)); err != nil || idx.Partial(caller) {
		t.Fatalf("caller parse: %v", err)
	}
	check := func(decl string) []protocol.Diagnostic {
		t.Helper()
		if err := idx.Update(header, []byte(decl)); err != nil || idx.Partial(header) {
			t.Fatalf("header parse: %v", err)
		}
		return idx.NativeTypeProblems(t.Context(), caller, []byte(src), func(path string) []byte {
			if protocol.FileURI(path) != header {
				t.Fatalf("unexpected read %s", path)
			}
			return []byte(decl)
		})
	}
	got := check(`void resize(unsigned width, unsigned height);
void read_value(int *out);
void copy_name(const char *);`)
	want := []struct{ token, msg string }{
		{"name", "Argument 2 expects unsigned, found char *"},
		{"out", "Argument 1 expects int *, found double *"},
		{"&value", "Argument 1 expects int *, found double *"},
		{`"bad"`, "Argument 1 expects int *, found string literal"},
		{"count", "Argument 1 expects char *, found unsigned"},
		{"23", "Argument 1 expects char *, found integer literal"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, expected := range want {
		before, _, _ := strings.Cut(src, expected.token+");")
		span := protocol.Range{Start: renamePosition(before), End: renamePosition(before + expected.token)}
		if d := got[i]; d.Code != "native.argument" || d.Severity != 1 || d.Range != span || d.Message != expected.msg {
			t.Errorf("got %+v, want %s at %v", d, expected.msg, span)
		}
	}
	if got := check("void resize(int, const char *); void read_value(const void *); void copy_name(unsigned);"); len(got) != 0 {
		t.Errorf("stale after header edit: %v", got)
	}
}

func TestCArgumentConversions(t *testing.T) {
	const caller = "file:///repo/run.c"
	for _, src := range []string{
		`void word(const char *); void run(char *p, void *v) {
            word(p); word(v); word("ok"); word(0); word(0x0U); word(0L); word(0UL); word(2-2); word((void *)0);
        }`,
		`void flag(_Bool); void relay(void *); void legacy(); void run(char *p) {
            flag(p); relay(p); legacy(p); legacy(1); legacy("s");
        }`,
		`void value(const int *); void run(signed int *p){int x=2; value(p); value(&x);}`,
		`void accept(double); void run(char *p){ {int p=40; accept(p);} accept(*p); accept(2); }`,
		`void trace(const char *, ...); void run(char *p){trace("%s", p);}`,
		`void number(int); void run(char *p) {
#define p 5
            number(p);
        }`,
		`void word(char *);
#define QUOTE(x) #x
void run(void){ QUOTE(word(12)); }`,
		`void number(int);
#define number(x) ((void)sizeof(x))
void run(char *p){ number(p); }`,
		`void f(int **); void run(int **p){ f(p); }`,
	} {
		idx := New("/repo")
		if err := idx.Update(caller, []byte(src)); err != nil || idx.Partial(caller) {
			t.Fatalf("invalid source %s: %v", src, err)
		}
		if d := idx.NativeTypeProblems(t.Context(), caller, []byte(src), nil); len(d) != 0 {
			t.Errorf("unexpected diagnostic for %s: %v", src, d)
		}
	}
}

func TestCArgumentIndependentOfSyntaxRecovery(t *testing.T) {
	const caller = "file:///repo/local.c"
	const src = `int broken = ;
static int same(double x, double y) { return x == y; }
static unsigned decode(const unsigned char * const src) { return *src; }
void run(double n) {
    unsigned char *ptr = 0;
    unsigned code = 0;
    if (n) {
        if (!same(ptr, n)) {
            code = decode(23);
        }
    }
}`
	idx := New("/repo")
	if err := idx.Update(caller, []byte(src)); err != nil || !idx.Partial(caller) {
		t.Fatalf("expected unrelated syntax error: %v", err)
	}
	got := idx.NativeTypeProblems(t.Context(), caller, []byte(src), nil)
	if len(got) != 2 || got[0].Range.Start.Line != 7 || got[1].Range.Start.Line != 8 {
		t.Fatalf("missed intact arguments: %+v", got)
	}
}

func TestCArgumentNestedFunction(t *testing.T) {
	const caller = "file:///repo/run.c"
	const src = `int scale(int); int save(int); int run(void){return save(scale("bad"));}`
	idx := New("/repo")
	if err := idx.Update(caller, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if got := idx.NativeTypeProblems(t.Context(), caller, []byte(src), nil); len(got) != 1 || got[0].Message != "Argument 1 expects int, found string literal" {
		t.Fatalf("missing nested literal: %v", got)
	}
}
