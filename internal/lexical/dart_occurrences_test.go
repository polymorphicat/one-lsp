package lexical

import (
	"strings"
	"testing"
)

func TestDartReferencesOutsideOrdinaryMethods(t *testing.T) {
	const lib = "file:///demo/code.dart"
	const use = "file:///demo/use.dart"
	const data = `class Item {}
int id(int v) => v;
`
	const app = `import 'code.dart';
extension on Item {
  int convert() => id(42);
}
class Compare {
  bool operator ==(Object other) => other is Item;
}
void f(){
  final a = Future<List<Item>>.value([]);
  consume<List<Item>>();
  final b = Box<Item?>();
  some.method<Item>(4);
}
`
	idx := New("/demo")
	dartPut(t, idx, lib, data)
	dartPut(t, idx, use, app)
	for _, tok := range []string{"Item {", "id(42)", "Item;", "Item>>.value", "Item>>()", "Item?>", "Item>(4)"} {
		name := "Item {}"
		if tok == "id(42)" {
			name = "id(int"
		}
		if got := idx.Definition(use, dartAt(t, app, tok)); len(got) != 1 || got[0].URI != lib || got[0].Range.Start != dartAt(t, data, name) {
			t.Errorf("%s: %v", tok, got)
		}
	}
	if sites := idx.References(t.Context(), lib, dartAt(t, data, "Item {}"), false); len(sites) != 6 {
		t.Errorf("type uses: %v", sites)
	}
}

func TestDartDocumentationLinks(t *testing.T) {
	const lib = "file:///demo/data.dart"
	const main = "file:///demo/app.dart"
	const data = `class Item {
  int size() => 1;
  Item.named();
}
int issue() => 2;
int helper() => 3;
`
	const app = `import 'data.dart';
import 'data.dart' as api;
/// ☀️🐈 [Item] appears before [Item.size].
/// See [api.Item.named] and [api.helper].
/// [issue] is the callback parameter.
/// [Item](https://example.test) [Item][label] [text][Item]
/// BACKTICK[Item]BACKTICK and \[Item] or ![Item].
/// BACKTICKBACKTICKBACKTICKdart
/// [Item] in example
/// BACKTICKBACKTICKBACKTICK
void run(int issue) { print(issue); }
/** 🧭 [Item]
 * Calls [api.helper] on demand. */
void call() {}
// [Item] plain text
final tag = '[Item] string';
class Box {
  /// Test [size] against [Item.missing].
  int count()=>1;
  int size()=>2;
}
`
	src := strings.ReplaceAll(app, "BACKTICK", "\x60")
	idx := New("/demo")
	dartPut(t, idx, lib, data)
	dartPut(t, idx, main, src)
	check := func(token, dest, target string) {
		t.Helper()
		got := idx.Definition(main, dartAt(t, src, token))
		if dest == "" {
			if len(got) != 0 {
				t.Errorf("%s should be empty, got %v", token, got)
			}
			return
		}
		raw := data
		if dest == main {
			raw = src
		}
		if len(got) != 1 || got[0].URI != dest || got[0].Range.Start != dartAt(t, raw, target) {
			t.Errorf("%s: got %v, want %s %s", token, got, dest, target)
		}
	}
	check("Item] appears", lib, "Item {")
	check("size].", lib, "size()")
	check("named]", lib, "named()")
	check("helper].", lib, "helper()")
	check("issue] is", main, "issue) {")
	check("size] against", main, "size()=>")
	check("helper] on", lib, "helper()")
	for _, tok := range []string{"Item](https", "Item][label", "Item]\n///", "Item]\x60", "Item] or", "Item].\n///", "Item] in example", "Item] plain", "Item] string", "missing]"} {
		check(tok, "", "")
	}
	refs := idx.References(t.Context(), lib, dartAt(t, data, "Item {"), false)
	if len(refs) != 6 {
		t.Errorf("expected named declaration + 5 links, got %v", refs)
	}
	dartPut(t, idx, lib, "class Other { int size()=>1; }")
	check("Item] appears", "", "")
	check("size].", "", "")
	check("helper] on", "", "")
	check("issue] is", main, "issue) {")
	dartPut(t, idx, lib, data)
	check("size].", lib, "size()")
}

func TestDartDocumentationAndLocalScope(t *testing.T) {
	const lib = "file:///demo/domain.dart"
	const src = `class Parent { Parent(Item name); }
class Item {
  int read() => 0;
}
`
	const uri = "file:///demo/app.dart"
	const app = `import 'domain.dart';
class Demo extends Parent {
  Demo(Item super.name) : value = Item();
  Demo.newValue(Item this.value) : super(Item());
  final Item value;
  String get name => '';
  void printName() {
    /// The [name] belongs to the nested function.
    void use(String name) { print(name); }
    use(this.name);
  }
}
`
	idx := New("/demo")
	dartPut(t, idx, lib, src)
	dartPut(t, idx, uri, app)
	for _, token := range []string{"Item super", "Item this"} {
		if got := idx.Definition(uri, dartAt(t, app, token)); len(got) != 1 || got[0].URI != lib || got[0].Range.Start != dartAt(t, src, "Item {") {
			t.Errorf("typed parameter %s: %v", token, got)
		}
	}
	for _, token := range []string{"name] belongs", "name); }"} {
		if got := idx.Definition(uri, dartAt(t, app, token)); len(got) != 1 || got[0].URI != uri || got[0].Range.Start != dartAt(t, app, "name) { print") {
			t.Errorf("nested function %s: %v", token, got)
		}
	}
	refs := idx.References(t.Context(), uri, dartAt(t, app, "name =>"), false)
	if len(refs) != 1 || refs[0].Range.Start != dartAt(t, app, "name);\n") {
		t.Errorf("getter captured a nested parameter: %v", refs)
	}
}
