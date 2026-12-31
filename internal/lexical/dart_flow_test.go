package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestDartCollectionFlow(t *testing.T) {
	const lib = "file:///app/types.dart"
	const main = "file:///app/view.dart"
	const domain = `class Left {
  int token() => 1;
  Left next() => this;
}
class Right { int token() => 2; }
class Store {
  final Map<String,Left> records = {};
  final Set<Left> items = {};
  Iterable<Left> get results => items;
  Left query() => Left();
  Right other() => Right();
}
class Custom { final List<Right> values = []; }
`
	const src = `import 'types.dart';
void run(Store a, Store b, bool prefer, Custom custom) {
  final one = a.records['current'];
  final two = b.records['old'];
  final chosen = one ?? two!;
  chosen.token(); // left coalesce
  final either = prefer ? a.query() : b.query().next();
  either.token(); // left ternary
  final mixed = prefer ? a.query() : b.other();
  mixed.token(); // no conflict
  final unknown = prefer ? a.query() : missing();
  unknown.token(); // no unknown
  final direct = <String,Right>{};
  final local = direct['key'];
  local.token(); // right literal
  final sequence = a.results.toList();
  for (final value in sequence) { value.token(); } // left list
  for (final v in a.records.values) { v.token(); } // left values
  for (final v in a.records.keys) { v.token(); } // no keys
  for (final v in custom.values) { v.token(); } // right custom
  final items = a.records.values;
  for (final v in items) { v.token(); } // left indirect
  for (final v in a.items.where((item)=>true)) { v.token(); } // left where
  for (final v in a.items.map((item)=>Right())) { v.token(); } // no map
  final again = a.items.toList();
  again[0].token(); // left subscript
  a.items.first.token(); // left first
  a.records.values.first.token(); // left first value
  a.items.where((v)=>true)[0].token(); // no iterable index
  final both = [...a.records.values, ...b.records.values].where((v)=>true);
  for (final v in both) { v.token(); } // left spreads
  for (final v in [...a.items, ...b.results]) { v.token(); } // left inline
  for (final v in [...a.items, ...custom.values]) { v.token(); } // no mixed
  for (final v in [...a.items, ...unknownList]) { v.token(); } // no missing
  final pairs=<(Left,Right)>[];
  for (final (v,w) in pairs) {
    v.token(); // left record
    w.token(); // right record
  }
  for (final (v,w,z) in pairs) { w.token(); } // no arity
  final implicit=<Left>[];
  implicit[0].token(); // left implicit
}
`
	idx := New("/app")
	dartPut(t, idx, lib, domain)
	dartPut(t, idx, main, src)
	run := func(idx *Index) {
		t.Helper()
		for _, line := range strings.Split(src, "\n") {
			_, label, ok := strings.Cut(line, "// ")
			if !ok {
				continue
			}
			token := line[strings.Index(line, "token()"):]
			site := dartAt(t, src, token)
			hits := idx.Definition(main, site)
			if strings.HasPrefix(label, "no ") {
				if len(hits) != 0 {
					t.Errorf("%s: %v", label, hits)
				}
				continue
			}
			target := "token() => 1"
			if strings.HasPrefix(label, "right ") {
				target = "token() => 2"
			}
			if len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != dartAt(t, domain, target) {
				t.Errorf("%s: got %v, want %s", label, hits, target)
			}
		}
	}
	run(idx)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	idx.Save(main, cache, indexcache.Key{1})
	cache.Flush()
	restored := New("/app")
	if !restored.Restore(main, cache, indexcache.Key{1}) {
		t.Fatal("missing file")
	}
	dartPut(t, restored, lib, domain)
	run(restored)
	dartPut(t, restored, lib, strings.ReplaceAll(domain, "Left query()", "Right query()"))
	if got := restored.Definition(main, dartAt(t, src, "token(); // left ternary")); len(got) != 0 {
		t.Errorf("stale branch type %v", got)
	}
	dartPut(t, restored, lib, domain)
	run(restored)
}

func TestDartCallbackInputType(t *testing.T) {
	const code = "file:///app/core.dart"
	const main = "file:///app/main.dart"
	const lib = `class Unit {
  int start() => 1;
}
class Wrong { int start() => 2; }
class Runner { int invoke(int Function(Unit) action) => action(Unit()); }
class Pile {
  int map(int Function(Wrong) transform)=>transform(Wrong());
}
`
	const app = `import 'core.dart';
void use(List<Unit> units, List<Wrong> wrong, Runner runner, Pile pile, bool ok) {
  final Unit outer = Unit();
  units.map((u) => u.start()); // list
  units.where((u) => u.start() > 0); // where
  units.any((units) => units.start() > 0); // closure shadow
  pile.map((u) => u.start()); // custom
  runner.invoke((v) => v.start()); // named
  missing((outer) => outer.start()); // no callback
  wrong.map((Unit u) => u.start()); // explicit
  for (final u in ok ? units : <Unit>[]) { u.start(); } // joined
  for (final u in ok ? units : <Wrong>[]) { u.start(); } // no joined
  for (final units in units) { units.start(); } // loop shadow
  final keyed = <String, Unit>{};
  keyed.values.first.start(); // first
  for (final unit in keyed.values) { unit.start(); } // keyed
}
`
	idx := New("/app")
	dartPut(t, idx, code, lib)
	dartPut(t, idx, main, app)
	check := func(token, want string) {
		t.Helper()
		got := idx.Definition(main, dartAt(t, app, token))
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%v: unexpected %v", token, got)
			}
		} else if len(got) != 1 || got[0].URI != code || got[0].Range.Start != dartAt(t, lib, want) {
			t.Errorf("%s: got %v, want %s", token, got, want)
		}
	}
	for _, token := range []string{"start()); // list", "start() > 0); // where", "start() > 0); // closure shadow", "start()); // named", "start()); // explicit", "start(); } // joined", "start(); } // loop shadow", "start(); // first", "start(); } // keyed"} {
		check(token, "start() => 1")
	}
	check("start()); // custom", "start() => 2")
	for _, token := range []string{"start()); // no callback", "start(); } // no joined", "first.start()", "values.first"} {
		check(token, "")
	}
	dartPut(t, idx, code, strings.Replace(lib, "(Unit) action", "(Wrong) action", 1))
	check("start()); // named", "start() => 2")
	dartPut(t, idx, code, strings.Replace(lib, "int invoke(", "int renamed(", 1))
	check("start()); // named", "")
	dartPut(t, idx, code, lib)
	check("start()); // named", "start() => 1")
}
