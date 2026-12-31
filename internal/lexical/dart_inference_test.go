package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestDartGenericResult(t *testing.T) {
	const lib = "file:///app/api.dart"
	const main = "file:///app/main.dart"
	const api = `class Unit { int value() => 1; }
class Wrong { int value() => 2; }
class Reader { Unit read() => Unit(); }
class T { int value() => 9; }
T wrap<T>(String label, T Function() make) => make();
Future<S?> choose<S,T>(Iterable<S> options, Future<T> Function(S) key) async => options.first;
T mixed<T>(T Function() make, T Function() other) => other();
T dynamicResult<T>(dynamic input) => input();
`
	const app = `import 'api.dart' as a;
class T { int value() => 3; }
Future<void> run(List<a.Unit> list, a.Reader reader, bool ok) async {
 final first=a.wrap('one', () => a.Unit());
 first.value(); // ok one
 final second=a.wrap('two', () { return reader.read(); });
 second.value(); // ok two
 final right=await a.choose(list, (a.Unit u) async => u.value());
 right.value(); // ok chosen
 final deferred=a.choose(list,(a.Unit u) async => u);
 deferred.value(); // no unawaited
 final unknown=a.wrap('x', () => missing());
 unknown.value(); // no unknown
 final wrong=a.wrap('x', () => a.Wrong());
 wrong.value(); // other
 final several=a.wrap('x', () { if(ok) return a.Wrong(); return a.Unit(); });
 several.value(); // no multiple
 final other=a.mixed(() => a.Unit(), () => a.Wrong());
 other.value(); // no conflict
 final no=a.dynamicResult(() => a.Unit());
 no.value(); // no dynamic
 final ignored=await a.choose(list,(a.Wrong w) async => w);
 ignored.value(); // no conflict param
 final another=a.wrap('x', () async => a.Unit());
 another.value(); // no implicit future
 final unused=a.wrap<Object>('x', () => a.Unit());
 unused.value(); // no explicit
 final constructor=a.wrap('x', () => a.Unit);
 constructor.value(); // no class literal
 final reference=a.wrap('x', () => reader.read);
 reference.value(); // no tear off
 final tear=a.wrap('x', () => a.Unit.new);
 tear.value(); // no ctor literal
 final unresolved=unknown(() => a.Unit());
 unresolved.value(); // no unknown function
 final listener=a.wrap('x', () => reader.read().value);
 listener.value(); // no nested tear off
}
`
	idx := New("/app")
	dartPut(t, idx, lib, api)
	dartPut(t, idx, main, app)
	check := func(index *Index, text string) {
		t.Helper()
		for _, line := range strings.Split(app, "\n") {
			_, label, ok := strings.Cut(line, "// ")
			if !ok {
				continue
			}
			want := ""
			if strings.HasPrefix(label, "ok ") {
				want = "value() => 1"
			}
			if label == "other" {
				want = "value() => 2"
			}
			if label == "ok two" && strings.Contains(text, "Wrong read") {
				want = "value() => 2"
			}
			if !strings.Contains(text, " wrap<T>") && label != "ok chosen" {
				want = ""
			}
			got := index.Definition(main, dartAt(t, app, "value(); // "+label))
			if want == "" {
				if len(got) != 0 {
					t.Errorf("%s: unexpected %v", label, got)
				}
			} else if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != dartAt(t, text, want) {
				t.Errorf("%s: %v want %s", label, got, want)
			}
		}
	}
	check(idx, api)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for i, uri := range []string{main, lib} {
		idx.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	restored := New("/app")
	for i, uri := range []string{main, lib} {
		if !restored.Restore(uri, cache, indexcache.Key{byte(i + 1)}) {
			t.Fatal("cache", uri)
		}
	}
	check(restored, api)
	for _, changed := range []string{strings.Replace(api, "Unit read() => Unit()", "Wrong read() => Wrong()", 1), strings.Replace(api, " wrap<T>", " gone<T>", 1), api} {
		dartPut(t, restored, lib, changed)
		check(restored, changed)
	}
}
