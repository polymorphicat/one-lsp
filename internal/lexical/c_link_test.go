package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCDeclarationReferencesAndFieldCache(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const header = "#ifndef API_H\n#define API_H\nstruct Input { int value; int unused; };\nstruct Output { int value; };\nextern int score(int);\n#endif\n"
	const source = "#include \"api.h\"\nint score(int n){return n;}\nint run(struct Input *row,struct Output out){ return /*😀*/ score(row->value) + out.value; }"
	const client = "#include \"api.h\"\nint forward(struct Input row){return score(row.value);}"
	files := []struct{ name, text string }{{"api.h", header}, {"main.c", source}, {"client.c", client}}
	src := New("/old")
	for i, f := range files {
		uri := "file:///old/" + f.name
		if err := src.Update(uri, []byte(f.text)); err != nil {
			t.Fatal(err)
		}
		src.Save(uri, cache, indexcache.Key{byte(i)})
	}
	cache.Flush()
	idx := New("/left", "/right")
	bodies := map[string]string{}
	read := func(uri string) (string, error) { return bodies[uri], nil }
	for _, root := range []string{"left", "right"} {
		for i, f := range files {
			uri := "file:///" + root + "/" + f.name
			bodies[uri] = f.text
			if !idx.Restore(uri, cache, indexcache.Key{byte(i)}) {
				t.Fatal("restore", uri)
			}
		}
	}
	for _, root := range []string{"left", "right"} {
		prefix := "file:///" + root + "/"
		api, main, other := prefix+"api.h", prefix+"main.c", prefix+"client.c"
		call := renamePosition(source[:strings.LastIndex(source, "score")])
		field := renamePosition(source[:strings.Index(source, "value")])
		def := func(uri string, line uint32, refs []protocol.Location) {
			t.Helper()
			if len(refs) != 1 || refs[0].URI != uri || refs[0].Range.Start.Line != line {
				t.Fatalf("want %s line %d, got %v", uri, line, refs)
			}
		}
		def(main, 1, idx.Definition(main, call))
		def(api, 4, idx.Declaration(main, call))
		def(api, 2, idx.Definition(main, field))
		def(api, 3, idx.Definition(main, renamePosition(source[:strings.LastIndex(source, "value")])))
		refs := idx.References(t.Context(), main, call, true)
		if len(refs) != 4 {
			t.Fatalf("missing calls %v", refs)
		}
		for _, site := range refs {
			if !strings.HasPrefix(site.URI, prefix) || !slices.Equal(idx.References(t.Context(), site.URI, site.Range.Start, true), refs) ||
				len(idx.References(t.Context(), site.URI, site.Range.Start, false)) != 2 {
				t.Fatalf("references from %v inconsistent, %v", site, refs)
			}
			_, _, edits, err := idx.RenameSites(t.Context(), site.URI, site.Range.Start, "weight", read)
			if err != nil || !slices.Equal(edits, refs) {
				t.Fatalf("rename from %v got %v %v", site, edits, err)
			}
		}
		refs = idx.References(t.Context(), main, field, true)
		if len(refs) != 3 || refs[0].URI != api || refs[1].URI != other || refs[2].Range.Start != field {
			t.Fatalf("fields %v", refs)
		}
		for _, site := range refs {
			_, _, edits, err := idx.RenameSites(t.Context(), site.URI, site.Range.Start, "amount", read)
			if err != nil || !slices.Equal(edits, refs) {
				t.Fatalf("rename field from %v got %v %v", site, edits, err)
			}
		}
		if _, _, _, err := idx.RenameSites(t.Context(), main, field, "unused", read); err == nil {
			t.Fatal("accepted collision")
		}
		incomplete := strings.Replace(source, "->value", "->v", 1)
		pos := renamePosition(incomplete[:strings.Index(incomplete, "->v")+3])
		if completions := idx.Complete(main, incomplete, pos); len(completions) != 1 || completions[0].Label != "value" {
			t.Fatal("prefix", completions)
		}
		// Changing one header must invalidate only that root, with no caller reparse.
		for _, bad := range []string{"int score(double);", "static int score(int);", "int score(int); int score(int);"} {
			if err := idx.Update(api, []byte(bad)); err != nil {
				t.Fatal(err)
			}
			def(main, 1, idx.Declaration(main, call))
			if got := idx.References(t.Context(), main, call, true); len(got) != 2 {
				t.Fatal("linked incompatible prototype", got)
			}
			if got := idx.Definition(main, field); len(got) != 0 {
				t.Fatal("stale field", got)
			}
		}
	}
}

func TestCFieldUnknownAndShadowedReceiver(t *testing.T) {
	idx := New("/src")
	const uri = "file:///src/main.c"
	const main = "struct A { int x; }; struct B { int x; };\nint run(struct A p) { int n = p.x; { struct B p; n += p.x; } return n; }\n"
	var text string
	read := func(string) (string, error) { return text, nil }
	at := renamePosition(main[:strings.Index(main, "p.x")+2])
	for _, extra := range []string{"", "int test(){ return query().x; }", "struct A obj = { .x=3 };", "#define GET(a) ((a)->x)\n"} {
		text = main + extra
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
		_, _, edits, err := idx.RenameSites(t.Context(), uri, at, "amount", read)
		if extra == "" {
			if err != nil || len(edits) != 2 || edits[1].Range.Start != at {
				t.Fatalf("shadow %v %v", err, edits)
			}
		} else if err == nil || len(edits) != 0 {
			t.Fatalf("unresolved %s %v", extra, edits)
		}
	}
}

func TestCTypedefFields(t *testing.T) {
	const api, src = "file:///src/api.h", "file:///src/client.c"
	files := map[string]string{
		api: "typedef struct Row { int size; } Entry;\ntypedef struct { int size; } Another;",
		src: "#include \"api.h\"\nint f(struct Row row, Entry *ptr, Another other){return row.size + ptr->size + other.size;}",
	}
	idx := New("/src")
	for uri, text := range files {
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	at := renamePosition(files[src][:strings.Index(files[src], "->")+2])
	read := func(uri string) (string, error) { return files[uri], nil }
	_, _, edits, err := idx.RenameSites(t.Context(), src, at, "length", read)
	if err != nil || len(edits) != 3 || edits[0].Range.Start.Line != 0 || edits[2].Range.Start != at {
		t.Fatalf("typedef %v %v", err, edits)
	}
	other := renamePosition(files[src][:strings.LastIndex(files[src], "size")])
	if defs := idx.Definition(src, other); len(defs) != 1 || defs[0].Range.Start.Line != 1 {
		t.Fatal(defs)
	}
}
