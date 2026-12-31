package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestDartReceiverPaths(t *testing.T) {
	const lib = "file:///project/domain.dart"
	const caller = "file:///project/use.dart"
	const data = `class FirstFailure { String explain() => 'a'; }
class SecondFailure { String explain() => 'b'; }
class Result { int measure() => 0; }
class Other { int measure() => 1; }
typedef Loader = Result Function(String name);
class Box { final Loader load; Box(this.load); int run() => load('x').measure(); }
Future<Map<String, Result>> find() async => {};
Future<Map<String, Other>> alternate() async => {};
`
	const app = `import 'domain.dart';
import 'domain.dart' as m;
int catchIt(SecondFailure e) {
  try { return 1; }
  on FirstFailure catch(e, trace) {
    e.explain(); // first
    trace.explain(); // stack
  } on m.SecondFailure catch(e) {
    e.explain(); // second
  } catch(e) {
    e.explain(); // unknown
  }
  e.explain(); // outside
  return 0;
}
Future<void> use(Loader read, Result notCallable) async {
  final packages = await find();
  final selected = packages['x'];
  selected.measure(); // nested
  final more = await alternate();
  final other = more['x'];
  other.measure(); // other
  final raw = find();
  final invalid = raw['x'];
  invalid.measure(); // noAwait
  packages.measure(); // noIndex
  read('item').measure(); // callback
  read.measure(); // noCall
  notCallable('item').measure(); // invalidCall
}
`
	idx := New("/project")
	dartPut(t, idx, lib, data)
	dartPut(t, idx, caller, app)
	first := dartAt(t, data, "explain() => 'a'")
	second := dartAt(t, data, "explain() => 'b'")
	result := dartAt(t, data, "measure() => 0")
	other := dartAt(t, data, "measure() => 1")
	check := func(at string, expected *protocol.Position) {
		t.Helper()
		got := idx.Definition(caller, dartAt(t, app, at))
		if expected == nil {
			if len(got) > 0 {
				t.Errorf("%s: unexpected jump %v", at, got)
			}
			return
		}
		if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != *expected {
			t.Errorf("%s: got %v, want %s:%v", at, got, lib, *expected)
		}
	}
	check("explain(); // first", &first)
	check("explain(); // second", &second)
	check("explain(); // outside", &second)
	check("measure(); // nested", &result)
	check("measure(); // other", &other)
	check("measure(); // callback", &result)
	for _, test := range []string{"explain(); // stack", "explain(); // unknown", "measure(); // noAwait", "measure(); // noIndex", "measure(); // noCall", "measure(); // invalidCall"} {
		check(test, nil)
	}
	if got := idx.Definition(lib, dartAt(t, data, "measure(); }")); len(got) != 1 || got[0].Range.Start != result {
		t.Errorf("field callback: %v", got)
	}

	dartPut(t, idx, lib, strings.ReplaceAll(data, "int measure()", "int gone()"))
	check("measure(); // nested", nil)
	check("measure(); // callback", nil)
	dartPut(t, idx, lib, data)
	check("measure(); // nested", &result)
	check("measure(); // callback", &result)
}

func TestDartCollectionOperators(t *testing.T) {
	const lib = "file:///app/lib.dart"
	const main = "file:///app/main.dart"
	const domain = `class Item { int size() => 1; }
class Other { int size() => 2; }
class Reader { Item call() => Item(); }
typedef Callback = Item Function(int value);
Future<Map<String,List<Item>>> fetch() async => {};
`
	const src = `import 'lib.dart';
import 'lib.dart' as m;
Future<void> run(List<Item> list, Set<Item> unique, Iterable<Item> items,
    Map<String, Item> map, List<Map<int,m.Item>> layers, Reader read, Callback cb) async {
  for (final x in unique) { x.size(); } // set for
  for (final x in items) { x.size(); } // iter for
  for (final x in list) { x.size(); } // list for
  for (final x in map) { x.size(); } // no map for
  unique[0].size(); // no set index
  items[0].size(); // no iter index
  list[0].size(); // list index
  map['k']!.size(); // map index
  layers[0][0]!.size(); // nested index
  layers[0].size(); // no partial index
  final all = await fetch();
  final xs = all['k'];
  for (final x in xs!) { x.size(); } // nested for
  final direct = all['k']![0];
  direct.size(); // nested via locals
  xs.size(); // no missing index
  try { throw Item(); }
  on Item /* reason */ catch (e) /* body */ { e.size(); } // typed catch
  final result = cb(1);
  result.size(); // alias result
  read().size(); // custom call
  read.size(); // no custom instance
}
`
	idx := New("/app")
	dartPut(t, idx, lib, domain)
	dartPut(t, idx, main, src)
	run := func(idx *Index, prefix string) {
		t.Helper()
		want := dartAt(t, domain, "size() => 1")
		for _, line := range strings.Split(src, "\n") {
			_, label, ok := strings.Cut(line, "// ")
			if !ok {
				continue
			}
			got := idx.Definition(main, dartAt(t, src, line[strings.Index(line, "size()"):]))
			if strings.HasPrefix(label, "no ") {
				if len(got) > 0 {
					t.Errorf("%s %s: unexpected %v", prefix, label, got)
				}
			} else if len(got) != 1 || got[0].Range.Start != want || got[0].URI != lib {
				t.Errorf("%s %s: %v, want %s:%v", prefix, label, got, lib, want)
			}
		}
	}
	run(idx, "cold")
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	uris := []string{lib, main}
	for i, uri := range uris {
		idx.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	restored := New("/app")
	for i, uri := range uris {
		if !restored.Restore(uri, cache, indexcache.Key{byte(i + 1)}) {
			t.Fatalf("restore %s", uri)
		}
	}
	run(restored, "cache")
	moved := strings.Replace(domain, "Item Function", "Other Function", 1)
	dartPut(t, restored, lib, moved)
	got := restored.Definition(main, dartAt(t, src, "size(); // alias result"))
	if len(got) != 1 || got[0].Range.Start != dartAt(t, moved, "size() => 2") {
		t.Errorf("changed callback: %v", got)
	}
	run(idx, "independent")
}

func TestDartNoSyntheticCollectionMember(t *testing.T) {
	const main = "file:///app/main.dart"
	const src = `class Item { int size() => 0; }
void use(Map<String,Item> collection) { collection['x'].size(); }
`
	for _, preface := range []string{"class Map<K,V> {}\n", "import 'shadow.dart';\n"} {
		idx := New("/app")
		dartPut(t, idx, "file:///app/shadow.dart", "class Map<K,V> {}")
		dartPut(t, idx, main, preface+src)
		if got := idx.Definition(main, dartAt(t, preface+src, "size();")); len(got) > 0 {
			t.Errorf("%s: %v", preface, got)
		}
	}
}
