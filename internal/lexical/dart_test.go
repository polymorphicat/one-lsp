package lexical

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func dartPut(t *testing.T, idx *Index, uri, src string) {
	t.Helper()
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if idx.Partial(uri) {
		t.Fatalf("unexpected parse error %s: %+v", uri, idx.Problems(uri))
	}
}
func dartAt(t *testing.T, src, substring string) protocol.Position {
	t.Helper()
	off := strings.Index(src, substring)
	if off < 0 {
		t.Fatal("missing test substring", substring)
	}
	return syntax.Positions([]byte(src))(off)
}

func TestDartDirectivesAndPackageBoundaries(t *testing.T) {
	idx := New("/project", "/other", "/project/nested")
	const caller = "file:///project/bin/app.dart"
	const lib = "file:///project/lib/tools.dart"
	const tools = "int twice(int n) => n * 2;\nint hidden() => 1;\nint _private() => 1;"
	dartPut(t, idx, lib, tools)
	dartPut(t, idx, "file:///project/lib/facade.dart", "export 'tools.dart' show twice, hidden;\nexport 'loop.dart';")
	dartPut(t, idx, "file:///project/lib/loop.dart", "export 'facade.dart';")
	dartPut(t, idx, "file:///other/lib/tools.dart", tools)
	dartPut(t, idx, "file:///project/nested/lib/tools.dart", tools)
	idx.DartConfig("/project/pubspec.yaml", []byte("name: math_app\n"))
	const src = `import 'package:math_app/facade.dart' as m hide hidden;
import '../lib/tools.dart' show hidden;
int good() => m.twice(hidden());
int bad() => twice(m.hidden() + m._private());
`
	dartPut(t, idx, caller, src)
	query := func(token string) []protocol.Location { return idx.Definition(caller, dartAt(t, src, token)) }
	for _, token := range []string{"twice(hidden", "hidden());", "hidden;"} {
		got := query(token)
		if len(got) != 1 || got[0].URI != lib {
			t.Errorf("definition(%s) = %v", token, got)
		}
	}
	for _, token := range []string{"twice(m.", "hidden() +", "_private()"} {
		if hits := query(token); len(hits) != 0 {
			t.Errorf("private or hidden %s resolved to %v", token, hits)
		}
	}
	// Multiple unprefixed imports must agree about a binding, including cycles.
	const conflict = "import '../lib/tools.dart'; import '../other.dart'; int f() => twice(1);"
	dartPut(t, idx, "file:///project/other.dart", tools)
	dartPut(t, idx, caller, conflict)
	if got := idx.Definition(caller, dartAt(t, conflict, "twice(1)")); len(got) != 0 {
		t.Fatalf("ambiguous import resolved to %v", got)
	}
	cfg := "/project/.dart_tool/package_config.json"
	const managed = "import 'package:math_app/tools.dart'; int f() => twice(2);"
	dartPut(t, idx, caller, managed)
	at := dartAt(t, managed, "twice(2)")
	for _, root := range []string{"../../other", "../nested", "..", "https://example.invalid/download/"} {
		idx.DartConfig(cfg, []byte(`{"configVersion":2,"packages":[{"name":"math_app","rootUri":"`+root+`","packageUri":"lib/"}]}`))
		hits := idx.Definition(caller, at)
		if (len(hits) > 0) != (root == "..") {
			t.Errorf("package root %q resolved to %v", root, hits)
		}
	}
	idx.DartConfig(cfg, []byte("{"))
	if got := idx.Definition(caller, at); len(got) > 0 {
		t.Fatal("malformed mapping retained old package", got)
	}
	idx.DartConfig(cfg, nil)
	if got := idx.Definition(caller, at); len(got) != 1 || got[0].URI != lib {
		t.Fatal("pubspec fallback", got)
	}
	for _, spec := range []string{"package:math_app/%2E%2E/other.dart", "../../other/lib/tools.dart", "file:///other/lib/tools.dart", "/project/lib/tools.dart", "dart:core", "other.dart?x=.dart"} {
		code := "import '" + spec + "'; int f() => twice(1);"
		dartPut(t, idx, caller, code)
		if got := idx.Definition(caller, dartAt(t, code, "twice(1)")); len(got) > 0 {
			t.Errorf("unsupported %q resolved to %v", spec, got)
		}
	}
}

const dartModel = `class Animal {
  int count(int x, {required int step}) => x * step;
  int _secret() => 7;
}
class Cat extends Animal {
  final int age;
  Cat(this.age);
  Cat.age(this.age);
  static Cat first() => Cat(0);
}
Future<Cat> find() async => Cat(3);
int twice(int x) => 2 * x;
`

const dartCaller = `import 'package:p/model.dart' as m;
Future<int> run(List<m.Cat> pets, Map<String,m.Cat> map) async {
  final cat = m.Cat.age(1);
  final other = m.Cat(2);
  final found = await m.find();
  for (final pet in pets) { print(pet.age); }
  print(map['k']!.age);
  print(found.age);
  print(m.Cat.first().age);
  print(cat.count(other.age, step: 2));
  return m.twice(cat.age);
}
`

func TestDartReceiverAndSignatureCache(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	idx := New("/a")
	idx.DartConfig("/a/pubspec.yaml", []byte("name: p"))
	files := []struct{ path, src string }{{"bin/app.dart", dartCaller}, {"lib/model.dart", dartModel}}
	for i, file := range files {
		uri := "file:///a/" + file.path
		dartPut(t, idx, uri, file.src)
		idx.Save(uri, cache, indexcache.Key{byte(i)})
	}
	cache.Flush()
	restored := New("/b", "/c")
	for _, root := range []string{"b", "c"} {
		restored.DartConfig(filepath.Join("/", root, "pubspec.yaml"), []byte("name: p"))
		for i, file := range files {
			if !restored.Restore("file:///"+root+"/"+file.path, cache, indexcache.Key{byte(i)}) {
				t.Fatal("missing cached Dart file", file.path)
			}
		}
	}
	dartPut(t, restored, "file:///c/lib/model.dart", "class Cat {}")
	for root, current := range map[string]*Index{"a": idx, "b": restored} {
		caller := "file:///" + root + "/bin/app.dart"
		model := "file:///" + root + "/lib/model.dart"
		check := func(token, expected string) {
			t.Helper()
			off := strings.Index(dartCaller, token) + strings.LastIndex(token, ".")
			point := syntax.Positions([]byte(dartCaller))(off + 1)
			hits := current.Definition(caller, point)
			if len(hits) != 1 || hits[0].URI != model || hits[0].Range.Start != dartAt(t, dartModel, expected) {
				t.Errorf("%s %q => %v expected %q", root, token, hits, expected)
			}
		}
		check("m.Cat(2)", "Cat(this.age)")
		check("m.Cat.age(1)", "age(this.age)")
		check("cat.count", "count(int")
		check("other.age", "age;")
		check("map['k']!.age", "age;")
		check("found.age", "age;")
		check("pet.age", "age;")
		check("first().age", "age;")
		check("step: 2", "step}")
		help := current.DartHover(caller, dartAt(t, dartCaller, "count("))
		if help == nil || help.Contents != "int count(int x, {required int step})" {
			t.Errorf("unexpected hover %+v", help)
		}
		refs := current.References(t.Context(), model, dartAt(t, dartModel, "age;"), false)
		if len(refs) != 8 {
			t.Errorf("expected 2 field parameters and 6 calls, got %v", refs)
		}
	}
	if got := restored.Definition("file:///c/bin/app.dart", dartAt(t, dartCaller, "count(")); len(got) > 0 {
		t.Error("stale member", got)
	}
}

func TestDartCompletionsAndScopedUses(t *testing.T) {
	idx := New("/repo")
	const caller = "file:///repo/main.dart"
	const src = `import 'model.dart' as m;
int test(m.Cat cat) {
 final age = cat.age;
 if (age>0) {final age = 7; print(age); }
 print("age $age");
 return cat.count(age, step: 1);
}`
	dartPut(t, idx, "file:///repo/model.dart", dartModel)
	dartPut(t, idx, caller, src)
	refs := idx.References(t.Context(), caller, dartAt(t, src, "age = cat"), false)
	if len(refs) != 3 {
		t.Errorf("local shadow or interpolation: %v", refs)
	}
	for _, pair := range []struct{ input, want string }{
		{"cat.co", "count"}, {"cat.", "age count"}, {"m.Cat.fi", "first"}, {"m.t", "twice"},
		{"cat._s", ""}, {"cat.fi", ""}, {"m.Cat.ag", "age"}, {"cat.coMM", ""},
	} {
		code := strings.Replace(src, "cat.count", pair.input, 1)
		at := syntax.Positions([]byte(code))(strings.Index(code, pair.input+"(") + len(pair.input))
		var labels []string
		for _, item := range idx.Complete(caller, code, at) {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, strings.Fields(pair.want)) {
			t.Errorf("completion(%s) = %v want %s", pair.input, labels, pair.want)
		}
	}
}

func TestDartScalarChecksAndRecovery(t *testing.T) {
	const caller = "file:///proj/app.dart"
	const model = "file:///proj/model.dart"
	const clean = `import 'model.dart';
int calc(Cat cat) {
 int x = 1;
 x = twice(2);
 double y = 2;
 int? z = null;
 return cat.count(x, step: 2);
}
String label() => 'ok';
`
	idx := New("/proj")
	dartPut(t, idx, model, dartModel)
	dartPut(t, idx, caller, clean)
	problems := func() []protocol.Diagnostic { return idx.DartTypeProblems(t.Context(), caller) }
	if got := problems(); len(got) > 0 {
		t.Fatalf("positive: %+v", got)
	}
	bad := strings.NewReplacer("x = 1", "x = false", "twice(2)", "twice('x')", "step: 2", "step: 1.5", "'ok'", "true").Replace(clean)
	dartPut(t, idx, caller, bad)
	items := problems()
	var codes []string
	for _, item := range items {
		codes = append(codes, item.Code)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []string{"dart.argument", "dart.argument", "dart.assignment", "dart.return"}) {
		t.Errorf("negative: %+v", items)
	}
	dartPut(t, idx, model, strings.Replace(dartModel, "twice(int x) => 2 * x", "twice(String x) => x.length", 1))
	if len(problems()) != 3 {
		t.Errorf("callee edit not visible: %+v", problems())
	}
	dartPut(t, idx, model, dartModel)
	dartPut(t, idx, caller, clean)
	if got := problems(); len(got) > 0 {
		t.Fatalf("recovery: %+v", got)
	}
}

func TestDartArgumentRules(t *testing.T) {
	const header = `class A {
  final int n;
  A({required this.n});
  int plus(int a, {int? b, required int step}) => (a+b!)*step;
  int add(int a, [int b=1]) => a+b;
}
`
	const good = `void valid() {
 final a = A(n:1);
 a.plus(1,step:3,b:null);
 a.add(1);
 a.add(1,2);
}
`
	const bad = `void invalid() {
 final a = A(n:'text');
 a.plus(1);
 a.add();
 a.add(1,2,3);
 a.plus(1, step:0, unknown:0);
 a.plus(1, step:1, step:2);
}
`
	idx := New("/repo")
	const uri = "file:///repo/calls.dart"
	dartPut(t, idx, uri, header+good)
	if errs := idx.DartTypeProblems(t.Context(), uri); len(errs) > 0 {
		t.Errorf("unexpected errors %+v", errs)
	}
	dartPut(t, idx, uri, header+bad)
	// The six invalid calls were checked against dart analyze (3.14.5).
	want := []string{"argument", "missingArgument", "missingArgument", "extraArgument", "unknownArgument", "duplicateArgument"}
	got := idx.DartTypeProblems(t.Context(), uri)
	if len(got) != len(want) {
		t.Fatalf("calls %+v", got)
	}
	for i, err := range got {
		if err.Code != "dart."+want[i] || int(err.Range.Start.Line) != i+7 {
			t.Errorf("issue %d: %+v", i, err)
		}
	}
}

func TestDartSuperParameters(t *testing.T) {
	const text = `class A {
 final String name;
 final int count;
 A(this.name, {this.count=0});
}
class B extends A {
 B(super.name,{super.count});
}
class C extends A {
 C(super.name):super(count: 3);
}
void main() {
 print(B("Alice",count: 1).count);
 print(C("Bob").name);
}
`
	idx := New("/repo")
	const uri = "file:///repo/sub.dart"
	dartPut(t, idx, uri, text)
	if errs := idx.DartTypeProblems(t.Context(), uri); len(errs) > 0 {
		t.Errorf("super constructor forwarding %+v", errs)
	}
	for _, pair := range []struct{ token, decl string }{{"name,{", "name;"}, {"count: 1", "count;"}} {
		got := idx.Definition(uri, dartAt(t, text, pair.token))
		if len(got) != 1 || got[0].Range.Start != dartAt(t, text, pair.decl) {
			t.Errorf("super parameter %q: %v", pair.token, got)
		}
	}
}

func TestDartRenameConstructorsAndLabels(t *testing.T) {
	const model = "file:///repo/model.dart"
	const caller = "file:///repo/main.dart"
	const api = `class Item {
 final int size;
 Item(this.size);
 Item.fixed({required this.size});
 int scale({required int factor}) => size*factor;
}
`
	const main = `import 'model.dart' show Item;
int value(Item first) => Item.fixed(size: first.size).scale(factor: 2);
final next = Item(1);`
	idx := New("/repo")
	dartPut(t, idx, model, api)
	dartPut(t, idx, caller, main)
	read := func(uri string) (string, error) {
		if uri == model {
			return api, nil
		}
		return main, nil
	}
	for _, test := range []struct {
		from, to string
		sites    int
	}{
		{"Item {", "RecordItem", 7},
		{"size;", "length", 6},
		{"factor}", "multiplier", 3},
		{"scale(", "multiply", 2},
		{"fixed(", "preset", 2},
	} {
		_, _, sites, err := idx.RenameSites(t.Context(), model, dartAt(t, api, test.from), test.to, read)
		if err != nil || len(sites) != test.sites {
			t.Errorf("rename %s: %v sites %v", test.from, err, sites)
		}
	}
	if _, _, _, err := idx.RenameSites(t.Context(), model, dartAt(t, api, "scale("), "size", read); err == nil {
		t.Error("rename to existing field should fail")
	}
}

func TestDartIncompleteEdits(t *testing.T) {
	const uri = "file:///repo/scratch.dart"
	idx := New("/repo")
	text := `import 'x.dart' as x show Shape;
class Box extends x.Shape {
  final int value;
  const Box({required this.value});
  int result(int a) { final b = x.convert(a); return b?.next(value) ?? 0; }
}
`
	for i := 1; i <= len(text); i++ {
		if err := idx.Update(uri, []byte(text[:i])); err != nil {
			t.Fatal(err)
		}
		if i%13 == 0 {
			at := syntax.Positions([]byte(text))(i)
			idx.Complete(uri, text[:i], at)
			idx.Definition(uri, at)
			idx.DartTypeProblems(t.Context(), uri)
		}
	}
	if idx.Partial(uri) {
		t.Fatal("valid syntax failed to recover")
	}
}

func TestDartRejectsUnverifiedMemberRename(t *testing.T) {
	const uri = "file:///repo/rename.dart"
	const base = `class Box { int measure() => 1; }
class Unrelated { int measure() => 2; }
int total(Box box,Unrelated other) => box.measure()+other.measure();
`
	idx := New("/repo")
	for _, extra := range []string{"", "int run(dynamic item) => item.measure();", "class Sub extends Box { int measure() => 3; }"} {
		src := base + extra
		dartPut(t, idx, uri, src)
		_, _, sites, err := idx.RenameSites(t.Context(), uri, dartAt(t, src, "measure() => 1"), "width", func(string) (string, error) { return src, nil })
		if extra == "" {
			if err != nil || len(sites) != 2 {
				t.Errorf("typed receivers: %v %v", sites, err)
			}
		} else if err == nil {
			t.Errorf("unsafe rename across %s: %v", extra, sites)
		}
	}
}

func TestDartNoImplicitConstructorAfterAddingNamedConstructor(t *testing.T) {
	const caller = "file:///repo/main.dart"
	const model = "file:///repo/model.dart"
	const code = "import 'model.dart'; final first=Box(); final second=Box.named();"
	idx := New("/repo")
	dartPut(t, idx, caller, code)
	for _, test := range []struct {
		declaration    string
		unnamed, named bool
	}{
		{"class Box {}", true, false},
		{"class Box { Box.named(); }", false, true},
		{"class Box { Box.named(); Box(); }", true, true},
		{"class Box { Box(); Box.named(); }", true, true},
	} {
		dartPut(t, idx, model, test.declaration)
		for use, want := range map[string]bool{"Box()": test.unnamed, "named()": test.named} {
			got := idx.Definition(caller, dartAt(t, code, use))
			if (len(got) == 1) != want {
				t.Errorf("%s with %s: %+v", use, test.declaration, got)
			}
		}
	}
}

func TestDartFunctionTypeParametersAreDeclarations(t *testing.T) {
	const file = "file:///repo/item.dart"
	const src = `class Item {
  String path() => 'home';
  factory Item.load({required int Function(String path, {bool? retry}) make}) => Item();
  void use(int nested(String path)) { path(); }
  bool retry() => true;
  Item();
}
typedef Read = String Function(String path);
typedef int Legacy(String path);
String path() => 'root';`
	idx := New("/repo")
	dartPut(t, idx, file, src)
	for _, marker := range []string{"path, {", "retry})", "path))", "path);\ntypedef", "path);\nString"} {
		at := dartAt(t, src, marker)
		got := idx.Definition(file, at)
		if len(got) != 1 || got[0].URI != file || got[0].Range.Start != at {
			t.Errorf("signature parameter %q resolved as %v", marker, got)
		}
		if uses := idx.References(t.Context(), file, at, false); len(uses) != 0 {
			t.Errorf("unreferenced parameter %q had callers: %v", marker, uses)
		}
	}
	got := idx.References(t.Context(), file, dartAt(t, src, "path() => 'home'"), false)
	if len(got) != 1 || got[0].Range.Start != dartAt(t, src, "path();") {
		t.Errorf("expected only the method call, got %v", got)
	}
}

func TestDartSeparateConstructorReferencesFromRename(t *testing.T) {
	const file = "file:///repo/item.dart"
	const src = "class Item { Item(); }"
	const main = "file:///repo/main.dart"
	const body = "import 'item.dart';\nItem make() => Item();"
	idx := New("/repo")
	dartPut(t, idx, file, src)
	dartPut(t, idx, main, body)
	ctor := dartAt(t, src, "Item()")
	want := dartAt(t, body, "Item()")
	got := idx.References(t.Context(), file, ctor, false)
	if len(got) != 1 || got[0].URI != main || got[0].Range.Start != want {
		t.Errorf("expected only constructor invocations, got %v", got)
	}
	asType := idx.References(t.Context(), file, dartAt(t, src, "Item {"), false)
	if len(asType) != 3 {
		t.Errorf("class references include its constructor, type and invocation, got %v", asType)
	}
	asUse := idx.References(t.Context(), main, want, false)
	if !slices.Equal(asType, asUse) {
		t.Errorf("type annotations and class invocations should find the same sites: %v vs %v", asType, asUse)
	}
	_, _, sites, err := idx.RenameSites(t.Context(), file, ctor, "RecordItem", func(uri string) (string, error) {
		if uri == main {
			return body, nil
		}
		return src, nil
	})
	if err != nil || len(sites) != 4 {
		t.Fatalf("rename should update the class and constructor: %v, %v", sites, err)
	}
}
