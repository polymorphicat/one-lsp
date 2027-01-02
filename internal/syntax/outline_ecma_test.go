package syntax_test

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

type ecmaSymbol struct {
	path string
	kind int
	body string
}

func checkECMAOutline(t *testing.T, file, source string, want []ecmaSymbol) {
	t.Helper()
	text := func(r protocol.Range) string {
		start, left := protocol.Offset(source, r.Start)
		end, right := protocol.Offset(source, r.End)
		if !left || !right || end < start {
			t.Fatalf("invalid UTF-16 range %+v", r)
		}
		return source[start:end]
	}
	var walk func(string, []*protocol.DocumentSymbol)
	walk = func(prefix string, nodes []*protocol.DocumentSymbol) {
		t.Helper()
		for _, node := range nodes {
			path := prefix + node.Name
			if len(want) == 0 || path != want[0].path || node.Kind != want[0].kind {
				t.Fatalf("unexpected %s (kind %d), remaining expectations %+v", path, node.Kind, want)
			}
			if selection := text(node.Selection); selection != node.Name {
				t.Errorf("%s selects %q", path, selection)
			}
			if body := text(node.Range); want[0].body != "" && body != want[0].body {
				t.Errorf("%s spans %q, want %q", path, body, want[0].body)
			}
			want = want[1:]
			walk(path+"/", node.Children)
		}
	}
	walk("", syntax.Outline([]byte(source), lexical.Grammar(file), lexical.Language(file)))
	if len(want) > 0 {
		t.Fatalf("missing symbols %+v", want)
	}
}

func TestECMAOutlineLoopBindings(t *testing.T) {
	source := strings.ReplaceAll(`class Tracker {
  async run(rows) {
    for (const [first, /* 🌿 */ set] of rows) { use(set); }
    for (const ignoreTarget of this.targets) { use(ignoreTarget); }
    for await (let {key: alias = fallback, nested: {leaf}, short = seed, [index]: pick, ...rest} of rows) {}
    for (var field in rows) {}
    for (existing of rows) {}
    for ([assigned] of rows) {}
    for ({key: target} in rows) {}
    for (this.current of rows) {}
    const [, head = initial, ...tail] = rows;
    ({other: reference} = rows);
  }
}`, "\n", "\r\n")
	for _, file := range []string{"loop.ts", "loop.tsx", "loop.js"} {
		t.Run(file, func(t *testing.T) {
			checkECMAOutline(t, file, source, []ecmaSymbol{
				{"Tracker", 5, source},
				{"Tracker/run", 6, ""},
				{"Tracker/run/first", 14, "first"},
				{"Tracker/run/set", 14, "set"},
				{"Tracker/run/ignoreTarget", 14, "ignoreTarget"},
				{"Tracker/run/alias", 13, "key: alias = fallback"},
				{"Tracker/run/leaf", 13, "leaf"},
				{"Tracker/run/short", 13, "short = seed"},
				{"Tracker/run/pick", 13, "[index]: pick"},
				{"Tracker/run/rest", 13, "...rest"},
				{"Tracker/run/field", 13, "field"},
				{"Tracker/run/head", 14, "head = initial"},
				{"Tracker/run/tail", 14, "...tail"},
			})
		})
	}
}

func TestTypeScriptOutlineParameterProperties(t *testing.T) {
	const ctor = `constructor(/* 😀 */ public readonly staticValue: string, plain: readonly string[],
    protected override value: number, readonly flag = true, private label?: string) {
    super();
    const local = { key: plain };
  }`
	const source = "class Item extends Base {\n  " + ctor + `
  getValue(value: string) { return value; }
}
class Other {
  public static staticValue(text: string) { return new Other(text); }
  public readonly staticValue: string;
  private constructor(staticValue: string) { this.staticValue = staticValue; }
}`
	checkECMAOutline(t, "items.ts", source, []ecmaSymbol{
		{"Item", 5, ""},
		{"Item/constructor", 9, ctor},
		{"Item/constructor/local", 14, "const local = { key: plain };"},
		{"Item/constructor/local/key", 7, "key: plain"},
		{"Item/staticValue", 7, "public readonly staticValue: string"},
		{"Item/value", 7, "protected override value: number"},
		{"Item/flag", 7, "readonly flag = true"},
		{"Item/label", 7, "private label?: string"},
		{"Item/getValue", 6, ""},
		{"Other", 5, ""},
		{"Other/staticValue", 6, "public static staticValue(text: string) { return new Other(text); }"},
		{"Other/staticValue", 7, ""},
		{"Other/constructor", 9, ""},
	})
}

func TestTypeScriptOutlineOverrideMethods(t *testing.T) {
	const method = "override render(container: Element): void { this.element = container; }"
	const first = "class A extends View { /* 🪴 */ " + method + " }"
	const second = "class B extends View { " + method + " }"
	checkECMAOutline(t, "views.ts", first+"\r\n"+second, []ecmaSymbol{
		{"A", 5, first},
		{"A/render", 6, method},
		{"B", 5, second},
		{"B/render", 6, method},
	})
}

func TestTypeScriptOutlineNestedConstructorProperties(t *testing.T) {
	const source = `class Outer {
  constructor(public outer = 0) {
    new class { constructor(private inner = 1) {} }();
    class Local { constructor(readonly value = 2) {} }
  }
}`
	checkECMAOutline(t, "nested.ts", source, []ecmaSymbol{
		{"Outer", 5, source},
		{"Outer/constructor", 9, ""},
		{"Outer/constructor/constructor", 9, "constructor(private inner = 1) {}"},
		{"Outer/constructor/constructor/inner", 7, "private inner = 1"},
		{"Outer/constructor/Local", 5, ""},
		{"Outer/constructor/Local/constructor", 9, ""},
		{"Outer/constructor/Local/value", 7, "readonly value = 2"},
		{"Outer/outer", 7, "public outer = 0"},
	})
}

func TestTypeScriptOutlineStaticBlockClassExpressions(t *testing.T) {
	const inner = "class Inner { constructor(/* 🍃 */ public value = 1, readonly extra = 2) {} }"
	const source = `class Outer {
  value = 0;
  static {
    new ` + inner + `();
    new class { constructor(private value = 3) {} }();
  }
}`
	for _, file := range []string{"static.ts", "static.tsx"} {
		t.Run(file, func(t *testing.T) {
			checkECMAOutline(t, file, source, []ecmaSymbol{
				{"Outer", 5, source},
				{"Outer/value", 7, "value = 0"},
				{"Outer/Inner", 5, inner},
				{"Outer/Inner/constructor", 9, ""},
				{"Outer/Inner/value", 7, "public value = 1"},
				{"Outer/Inner/extra", 7, "readonly extra = 2"},
				{"Outer/constructor", 9, "constructor(private value = 3) {}"},
				{"Outer/constructor/value", 7, "private value = 3"},
			})
		})
	}
}

func TestTypeScriptOutlineClassExpressionBindings(t *testing.T) {
	const source = `const Bound = class Named { constructor(public first = 1) {} };
class Holder { field = class Named { constructor(private second = 2) {} }; }
const obj = { item: class Named { constructor(readonly third = 3) {} } };
new class { constructor(public local = 4) {} }();`
	checkECMAOutline(t, "bindings.ts", source, []ecmaSymbol{
		{"Bound", 14, ""},
		{"Bound/constructor", 9, ""},
		{"Bound/first", 7, "public first = 1"},
		{"Holder", 5, ""},
		{"Holder/field", 7, ""},
		{"Holder/field/constructor", 9, ""},
		{"Holder/field/second", 7, "private second = 2"},
		{"obj", 14, ""},
		{"obj/item", 7, ""},
		{"obj/item/constructor", 9, ""},
		{"obj/item/third", 7, "readonly third = 3"},
		{"constructor", 9, ""},
		{"constructor/local", 7, "public local = 4"},
	})
}

func TestTypeScriptOutlineConstructorSignatures(t *testing.T) {
	const source = `class Box {
  constructor(value: number);
  constructor(value: string);
  constructor(public value: string | number) {}
  Constructor() {}
}
declare class Ambient { constructor(value: string); }
interface Factory { constructor(input: string): number; }
const object = { constructor(input: string) { return input; } };`
	checkECMAOutline(t, "overloads.ts", source, []ecmaSymbol{
		{"Box", 5, ""},
		{"Box/constructor", 9, ""},
		{"Box/constructor", 9, ""},
		{"Box/constructor", 9, "constructor(public value: string | number) {}"},
		{"Box/value", 7, "public value: string | number"},
		{"Box/Constructor", 6, "Constructor() {}"},
		{"Ambient", 5, ""},
		{"Ambient/constructor", 9, ""},
		{"Factory", 11, ""},
		{"Factory/constructor", 6, ""},
		{"object", 14, ""},
		{"object/constructor", 6, "constructor(input: string) { return input; }"},
	})
}
