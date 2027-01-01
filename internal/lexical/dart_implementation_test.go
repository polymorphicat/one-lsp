package lexical

import (
	"context"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestDartImplementations(t *testing.T) {
	const root = "file:///project/"
	const caller = root + "app.dart"
	const api = root + "api.dart"
	const impl = root + "impl.dart"
	const alias = root + "alias.dart"
	const run = `import 'api.dart' as lib;
import 'alias.dart';
void run(lib.Tool t, Local other, int n) {
  final first = lib.Tool();
  t.draw(n);
  other.draw(2);
  t.missing();
  lib.Tool.reset();
  unknown.draw(3);
}`
	const service = `class Tool {
  Tool();
  int draw(int x) => x;
  static void reset() {}
}`
	const classes = `import 'public.dart' as p;
import 'alias.dart';
import 'other.dart' as wrong;
class Basic extends p.Tool { int draw(int x) => 10; }
class Child extends Basic {}
class Leaf extends Child { int draw(int x) => 20; }
class Both extends Basic implements Local { int draw(int x) => 30; }
class Side {}
class Marker {}
class Third extends Side implements Marker, p.Tool { int draw(int x) => 40; }
class Via implements Local { int draw(int x) => 50; }
class Same extends wrong.Tool { int draw(int x) => 60; }
class Missing implements ghost.Tool { int draw(int x) => 70; }
class Cycle extends Loop { int draw(int x) => 80; }
class Static extends p.Tool { static int draw(int x) => 90; }
class Generic<T> {}
class Argument extends Generic<p.Tool> { int draw(int x) => 100; }`
	files := map[string]string{
		caller: run, api: service, impl: classes, alias: `import 'api.dart' as p;
typedef Local = Forward;
typedef Forward = p.Tool;
typedef Loop = Other;
typedef Other = Loop;`,
		root + "public.dart":      "export 'api.dart' show Tool;",
		root + "other.dart":       service,
		root + "hidden.dart":      "import 'api.dart' hide Tool; class Hidden implements Tool { int draw(int x)=>-1; }",
		root + "ambiguous.dart":   "import 'api.dart'; import 'other.dart'; class Maybe implements Tool { int draw(int x)=>-2; }",
		root + "nested/skip.dart": "import '../api.dart'; class Outside extends Tool { int draw(int x)=>-3; }",
		"file:///other/api.dart":  service,
		"file:///other/skip.dart": "import 'api.dart'; class Elsewhere extends Tool { int draw(int x)=>-4; }",
	}
	idx := New("/project", "/project/nested", "/other")
	var uris []string
	for uri, body := range files {
		dartPut(t, idx, uri, body)
		uris = append(uris, uri)
	}
	check := func(idx *Index) {
		t.Helper()
		expect := func(use string, want ...string) {
			t.Helper()
			scans := 0
			got := idx.DartImplementations(t.Context(), caller, dartAt(t, run, use), nil, func(path string) bool { scans++; return true })
			if len(got) != len(want) {
				t.Errorf("%s got %v, want %v", use, got, want)
				return
			}
			for i, name := range want {
				if got[i].URI != impl || got[i].Range.Start != dartAt(t, classes, name) {
					t.Errorf("%s got %v, want %s", use, got[i], name)
				}
			}
			if len(want) == 0 && scans != 0 {
				t.Errorf("unresolved or non-dispatch target %s scanned workspace", use)
			}
		}
		expect("Tool();", "Basic extends", "Child extends", "Leaf extends", "Both extends", "Third extends", "Via implements", "Static extends")
		for _, use := range []string{"draw(n)", "draw(2)"} {
			expect(use, "draw(int x) => 10;", "draw(int x) => 20;", "draw(int x) => 30;", "draw(int x) => 40;", "draw(int x) => 50;")
			if defs := idx.Definition(caller, dartAt(t, run, use)); len(defs) != 1 || defs[0].URI != api || defs[0].Range.Start != dartAt(t, service, "draw(") {
				t.Errorf("definition %s: %v", use, defs)
			}
		}
		for _, use := range []string{"n);", "reset();", "missing();", "draw(3)"} {
			expect(use)
		}
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		at := dartAt(t, run, "draw(n)")
		if got := idx.DartImplementations(cancelled, caller, at, nil, func(string) bool { t.Fatal("cancelled scan"); return true }); len(got) != 0 {
			t.Fatal(got)
		}
		if got := idx.DartImplementations(t.Context(), caller, at, nil, func(string) bool { return false }); len(got) != 0 {
			t.Fatal("partial scan", got)
		}
	}
	check(idx)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for i, uri := range uris {
		idx.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	restored := New("/project", "/project/nested", "/other")
	for i, uri := range uris {
		if !restored.Restore(uri, cache, indexcache.Key{byte(i + 1)}) {
			t.Fatal("cache", uri)
		}
	}
	check(restored)
	dartPut(t, restored, alias, strings.Replace(files[alias], "api.dart", "other.dart", 1))
	if got := restored.DartImplementations(t.Context(), caller, dartAt(t, run, "draw(n)"), nil, nil); len(got) != 4 {
		t.Errorf("changed alias: %v", got)
	}
	dartPut(t, restored, alias, files[alias])
	check(restored)
}

func TestDartImplementationMixinsAndTypeParameters(t *testing.T) {
	const uri = "file:///app/mix.dart"
	const src = `class Parent {}
mixin Color { int shade() => 1; }
class Child extends Parent with Color { int shade() => 2; }
class Via = Parent with Color;
enum Kind with Color { red, blue }
typedef Shadowed<Parent> = Parent;
class Unrelated extends Shadowed<int> {}
typedef Alias<T> = Parent;
class Related extends Alias<int> {}
void use(Color c) { c.shade(); }`
	idx := New("/app")
	dartPut(t, idx, uri, src)
	for _, tc := range []struct {
		use  string
		want []string
	}{
		{"Parent {}", []string{"Child extends", "Via =", "Related extends"}},
		{"Color {", []string{"Child extends", "Via =", "Kind with"}},
		{"shade();", []string{"shade() => 2"}},
	} {
		got := idx.DartImplementations(t.Context(), uri, dartAt(t, src, tc.use), nil, nil)
		if len(got) != len(tc.want) {
			t.Errorf("%s got %v, want %v", tc.use, got, tc.want)
			continue
		}
		for i, key := range tc.want {
			if got[i].URI != uri || got[i].Range.Start != dartAt(t, src, key) {
				t.Errorf("%s got %v want %s", tc.use, got[i], key)
			}
		}
	}
}
