package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// Compare complete sets at UTF-16 token starts. Duplicate locations are errors.
type tsNavigationPoint struct {
	uri string
	at  protocol.Position
}

func tsPoint(uri, src, snippet string) tsNavigationPoint {
	start := strings.Index(src, snippet)
	if start < 0 {
		panic("test token not found: " + snippet)
	}
	return tsNavigationPoint{uri, syntax.Positions([]byte(src))(start)}
}

func checkTSNavigation(t *testing.T, s *session, method string, query tsNavigationPoint, expected ...tsNavigationPoint) {
	t.Helper()
	answer, err := s.query(request{Method: "textDocument/" + method}, params{Document: document{URI: query.uri}, Position: query.at})
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	got, _ := answer.([]protocol.Location)
	want := map[tsNavigationPoint]bool{}
	for _, p := range expected {
		want[p] = true
	}
	for _, loc := range got {
		point := tsNavigationPoint{loc.URI, loc.Range.Start}
		if !want[point] {
			t.Errorf("%s at %v returned unexpected %v, expected %v", method, query, point, expected)
		}
		delete(want, point)
	}
	if len(want) > 0 {
		t.Errorf("%s at %v missing %v, got %v", method, query, want, got)
	}
}

func TestTypeScriptNavigationTargets(t *testing.T) {
	const palette = `export interface Painter { draw(n: number): number }
export interface Empty { erase(): void }
export interface Low { kind: 'low'; cost(): number; price: number }
export interface High { kind: 'high'; cost(): number; price: number }
export interface Decoy { cost(): number; price: number }
export interface Swatch { code: string }
export interface Swatch { rgb: number }
export namespace Colors { export const red = 1 }
export namespace Colors { export const blue = 2 }`
	const main = `import {Painter, Low, High, Swatch, Colors} from './palette';
function render(p: Painter) { return /* 🌳 */ p.draw(1) }
function cost(x: Low | High) { return x.cost() + x.price }
function read(x: Low | High) { return x.cost }
function only(x: Low | High) { if (x.kind === 'high') return x.cost(); }
function paint(value: Swatch) { return value.code }
const item = Colors.red;`
	const red = "import {Painter as Pen} from './palette'; export class Red implements Pen { draw(n: number) {return n} }"
	const blue = "import {Painter} from './palette'; export class Blue implements Painter { draw(n: number) {return n+1} }"
	for _, count := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			write("tsconfig.json", `{"compilerOptions":{"strict":true,"target":"es2022","module":"commonjs"}}`)
			for i := range count {
				write(fmt.Sprintf("extra%d.ts", i), "export {}")
			}
			lib := write("palette.ts", palette)
			app := write("main.ts", main)
			one := write("red.ts", red)
			two := write("blue.ts", blue)
			write("unrelated.ts", `export interface Painter { draw(n: number): number }
export class Red implements Painter { draw(n: number){return n} }
export interface Swatch { code: string }
export namespace Colors { export const red = 0 }`)
			s := tsSession(t, root)
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: main}})
			a := func(text string) tsNavigationPoint { return tsPoint(app, main, text) }
			d := func(text string) tsNavigationPoint { return tsPoint(lib, palette, text) }
			second := func(src, uri, name string, n int) tsNavigationPoint {
				i := 0
				for range n {
					at := strings.Index(src[i:], name)
					if at < 0 {
						t.Fatal("missing", name)
					}
					i += at + len(name)
				}
				return tsNavigationPoint{uri, syntax.Positions([]byte(src))(i - len(name))}
			}
			q := func(method string, at tsNavigationPoint, want ...tsNavigationPoint) {
				t.Helper()
				checkTSNavigation(t, s, method, at, want...)
			}
			q("declaration", a("p.draw"), a("p: Painter"))
			q("typeDefinition", a("p.draw"), d("Painter"))
			q("definition", a("draw(1)"), d("draw(n"))
			q("declaration", a("draw(1)"), d("draw(n"))
			for _, at := range []tsNavigationPoint{a("draw(1)"), d("draw(n")} {
				q("implementation", at, tsPoint(one, red, "draw(n"), tsPoint(two, blue, "draw(n"))
			}
			q("implementation", d("Painter"), tsPoint(one, red, "Red"), tsPoint(two, blue, "Blue"))
			q("implementation", d("Empty"))
			low, high := d("cost()"), second(palette, lib, "cost()", 2)
			q("definition", a("cost() +"), low, high)
			q("definition", a("cost }"), low, high)
			q("definition", a("price }"), d("price:"), second(palette, lib, "price:", 2))
			q("definition", a("cost();"), high)
			q("definition", a("Swatch)"), d("Swatch"), second(palette, lib, "Swatch", 2))
			q("definition", a("Colors.red"), d("Colors"), second(palette, lib, "Colors", 2))
			doc := document{URI: two, Version: 1, Text: "export class Blue {draw(n: number){return n}}"}
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			q("implementation", a("draw(1)"), tsPoint(one, red, "draw(n"))
			s.changeDocument("textDocument/didClose", params{Document: doc})
			q("implementation", a("draw(1)"), tsPoint(one, red, "draw(n"), tsPoint(two, blue, "draw(n"))
		})
	}
}

func TestTypeScriptNavigationOverloadAndBoundaries(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const model = `export interface Service {
  serve(x: number): number;
  serve(x: string): string;
}`
	const main = `import {Service} from './service';
function run(s: Service) {return s.serve("a")}`
	lib := write("service.ts", model)
	app := write("app.ts", main)
	if err := os.Mkdir(filepath.Join(root, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	write("other/tsconfig.json", "{}")
	write("other/impl.ts", "import {Service} from '../service'; export class Wrong implements Service {serve(x:any){return x}}")
	s := tsSession(t, root)
	s.ctx = t.Context()
	q := func(method string, at tsNavigationPoint, want ...tsNavigationPoint) {
		t.Helper()
		checkTSNavigation(t, s, method, at, want...)
	}
	call := tsPoint(app, main, "serve(")
	q("definition", call, tsPoint(lib, model, "serve(x: string)"))
	q("implementation", call)
	for _, src := range []string{"", "export interface Service {", "export interface Gone {serve(): void}"} {
		doc := document{URI: lib, Version: 1, Text: src}
		s.changeDocument("textDocument/didOpen", params{Document: doc})
		q("definition", call)
		q("implementation", call)
		q("typeDefinition", tsPoint(app, main, "s.serve"))
		s.changeDocument("textDocument/didClose", params{Document: doc})
	}
	for _, method := range []string{"implementation", "typeDefinition", "definition", "declaration"} {
		q(method, tsNavigationPoint{app, protocol.Position{Line: 999}})
		q(method, tsNavigationPoint{fileURI(filepath.Join(root, "missing.ts")), protocol.Position{}})
	}
}

func TestTypeScriptCallTypeDefinitions(t *testing.T) {
	const model = `export interface Item { id: number }
export function make(): Item { return {id: 1} }
export function label(): string { return "" }
export function fetch(): Promise<Item> { return Promise.resolve(make()) }
export function read(): Promise<number> { return Promise.resolve(1) }
export const testItem = (item: Item) => item.id > 0;
export const options = { valid: (item: Item) => item.id === 1 };
export function choose(n: number): number;
export function choose(s: string): string;
export function choose(key: any){ return key }
export interface Port {
  select(n: number): number;
  select(s: string): string;
  use(n: number): void;
  value(): Item;
}`
	const main = `import {make as newItem, label, fetch, read, choose, Port, testItem, options} from './model';
function run(port: Port) { return [newItem(),label(),fetch(),read(),choose(1),port.select(1),port.use(1),port.value(),testItem(newItem()),options.valid(newItem())] }`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("model.ts", model)
	app := write("main.ts", main)
	s := tsSession(t, root)
	s.ctx = t.Context()
	for _, tc := range []struct{ call, want string }{
		{"newItem()", "Item {"}, {"label()", "label()"}, {"fetch()", "Item {"},
		{"read()", ""}, {"choose(1)", "choose(key:"}, {"select(1)", "select(s:"},
		{"use(1)", "use(n:"}, {"value()", "Item {"},
		{"testItem(newItem", "testItem ="}, {"valid(newItem", "valid:"},
	} {
		var want []tsNavigationPoint
		if tc.want != "" {
			want = append(want, tsPoint(lib, model, tc.want))
		}
		at := tsPoint(app, main, tc.call)
		checkTSNavigation(t, s, "typeDefinition", at, want...)
	}
	for _, tc := range []struct{ call, selected string }{{"choose(1)", "choose(n:"}, {"select(1)", "select(n:"}} {
		checkTSNavigation(t, s, "definition", tsPoint(app, main, tc.call), tsPoint(lib, model, tc.selected))
	}
}

func TestTypeScriptImplementationCacheSeparation(t *testing.T) {
	const contract = "export interface Worker { run(): void }"
	const caller = "import {Worker} from './api'; function use(w:Worker) {w.run()}"
	const active = "import {Worker} from './api'; export class Active implements Worker { run() {} }"
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	for i := range tsFileLimit {
		write(fmt.Sprintf("noise%d.ts", i), "export {}")
	}
	lib := write("api.ts", contract)
	app := write("client.ts", caller)
	impl := write("worker.ts", active)
	s := tsSession(t, root)
	s.ctx = t.Context()
	query := tsPoint(lib, contract, "run()")
	call := tsPoint(app, caller, "run()")
	body := tsPoint(impl, active, "run()")
	checkTSNavigation(t, s, "references", query, call, body)
	saved := s.manifest.tsReferences
	if saved == nil {
		t.Fatal("missing reference cache")
	}
	checkTSNavigation(t, s, "implementation", query, body)
	if s.manifest.tsReferences != saved {
		t.Fatal("an implementation lookup replaced the references")
	}
	checkTSNavigation(t, s, "references", query, call, body)
	doc := document{URI: app, Text: strings.Replace(caller, "w.run()", "w.missing()", 1), Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	absent := tsPoint(app, doc.Text, "missing")
	for _, method := range []string{"implementation", "typeDefinition", "definition", "declaration"} {
		checkTSNavigation(t, s, method, absent)
	}
}

func TestTypeScriptNavigationMissingModule(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const text = "import {Pen} from './missing'; function use(p:Pen){p.draw()}"
	app := write("main.ts", text)
	write("decoy.ts", "export class Pen {draw() {}}")
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Text: text, Version: 1}})
	for _, at := range []string{"Pen}", "draw()"} {
		for _, method := range []string{"implementation", "typeDefinition", "definition", "declaration"} {
			checkTSNavigation(t, s, method, tsPoint(app, text, at))
		}
	}
}

func TestJavaScriptNavigationTypeAndDeclaration(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const item = "export class Item { save(){ return 1 } }"
	const main = "import {Item} from './item'; const current=new Item(); current.save()"
	lib := write("item.js", item)
	app := write("main.js", main)
	write("decoy.js", item)
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Text: main, Version: 1}})
	checkTSNavigation(t, s, "declaration", tsPoint(app, main, "current.save"), tsPoint(app, main, "current=new"))
	checkTSNavigation(t, s, "typeDefinition", tsPoint(app, main, "current.save"), tsPoint(lib, item, "Item"))
}

func TestTypeScriptImplementationInheritedReceiver(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "adapters"), 0700); err != nil {
		t.Fatal(err)
	}
	write := tsGraphWriter(t, root)
	const api = "export interface Base { list(): number }\nexport interface Group extends Base {}"
	const caller = "import {Group} from './api'; function select(g: Group){ return g.list() }"
	const active = "import {Group} from '../api'; export class Active implements Group { list(){return 1} }"
	const sibling = "import {Base} from '../api'; export class Other implements Base { list(){return 2} }"
	lib := write("api.ts", api)
	app := write("client.ts", caller)
	one := write("adapters/active.ts", active)
	two := write("adapters/sibling.ts", sibling)
	for i := range tsFileLimit {
		write(fmt.Sprintf("adapters/user%d.ts", i), strings.Replace(caller, "./api", "../api", 1))
	}
	s := tsSession(t, root)
	s.ctx = t.Context()
	use := tsPoint(app, caller, "list()")
	decl := tsPoint(lib, api, "list()")
	match := tsPoint(one, active, "list()")
	checkTSNavigation(t, s, "definition", use, decl)
	checkTSNavigation(t, s, "implementation", use, match)
	checkTSNavigation(t, s, "implementation", decl, match, tsPoint(two, sibling, "list()"))
}

func TestTypeScriptNavigationDefinitionPairs(t *testing.T) {
	const model = `export class Item {
  constructor(s: string);
  constructor(n: number);
  constructor(key: unknown) {}
}
export class Plain {}
export class Service {
  execute(label: string) {return label}
}
export interface Event { (handler: () => void): void }
export interface Bus { readonly changed: Event }
export interface Paths { join(part: string): string }
declare const paths: Paths;
export const join = paths.join;
const worker = new Service();
export const forward = worker.execute.bind(worker);
export namespace debug { export const active: string = "a" }
export interface Panel { provide(): string }`
	const app = `import {Item as Entry, Plain, Bus, join, forward, debug, Panel} from './model';
import * as api from './model';
const entry = new Entry(42);
const other = new api.Item("test");
const plain = new Plain();
const value = Entry;
function consume(bus: Bus){ bus.changed(() => {}); return join("a") + forward("b") }
class Selection {
  get current(){ return 1 }
  set current(n: number) {}
}
const read: typeof debug = { get active(){return "a"} };
const typed = <Panel>{ provide(){return "a"} };`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("model.ts", model)
	src := write("main.ts", app)
	write("decoy.ts", model)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: src, Version: 1, Text: app}})
	a := func(name string) tsNavigationPoint { return tsPoint(src, app, name) }
	d := func(name string) tsNavigationPoint { return tsPoint(lib, model, name) }
	query := func(at string, expected ...tsNavigationPoint) {
		t.Helper()
		checkTSNavigation(t, s, "definition", a(at), expected...)
	}
	query("Entry(42)", d("Item {"), d("constructor(n:"))
	query("Item(\"test\")", d("Item {"), d("constructor(s:"))
	query("Plain()", d("Plain {"))
	query("Entry;", d("Item {"))
	query("changed(", d("changed:"), d("(handler:"))
	query("join(\"a\")", d("join ="), d("join(part:"))
	query("forward(\"b\")", d("forward ="), d("execute("))
	query("current()", a("current()"), a("current(n:"))
	query("current(n:", a("current()"), a("current(n:"))
	query("active()", d("active:"))
	query("provide()", d("provide()"))
	for _, tc := range []struct{ call, target string }{
		{"Entry(42)", "constructor(key:"}, {"Item(\"test\")", "constructor(key:"},
		{"Plain()", "Plain {"}, {"Entry;", "Item {"}, {"changed(", "Event {"},
		{"join(\"a\")", "join(part:"}, {"forward(\"b\")", "execute("},
	} {
		checkTSNavigation(t, s, "typeDefinition", a(tc.call), d(tc.target))
	}
}

func TestTypeScriptDeclarationNames(t *testing.T) {
	for _, test := range []struct {
		text string
		want bool
	}{
		{"object.run(); object?.run()", false},
		{"x.run(); function running() {}", false},
		{"obj.run(); class Child {run() {}}", true},
		{"x.run(); const typed = {['run'](){}}", true},
		{"class Child {run = () => {}}", true},
	} {
		if got := containsSpelling([]byte(test.text), []byte("run"), tsNonAccessIndex); got != test.want {
			t.Errorf("%q: got %t, want %t", test.text, got, test.want)
		}
	}
}

func TestTypeScriptSuperImplementations(t *testing.T) {
	const model = `export class Base { protected perform(): number { return 0 } }
export class Mid extends Base { protected override perform(): number { return super.perform() } }`
	const active = `import {Mid} from "./model";
export class Active extends Mid { protected override perform(): number { return super.perform() } run() { return this.perform() } }
export class Other extends Mid { protected override perform(): number { return super.perform() } }`
	const leaf = `import {Active} from "./active";
export class Leaf extends Active { protected override perform(): number { return super.perform() } }`
	for _, noise := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(noise), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			lib := write("model.ts", model)
			app := write("active.ts", active)
			child := write("leaf.ts", leaf)
			for i := range noise {
				write(fmt.Sprintf("unrelated%d.ts", i), "export {}")
			}
			s := tsSession(t, root)
			s.ctx = t.Context()
			a := func(text string) tsNavigationPoint { return tsPoint(app, active, text) }
			d := func(text string) tsNavigationPoint { return tsPoint(lib, model, text) }
			checkTSNavigation(t, s, "implementation", a("super.perform()"), d("Mid extends"))
			checkTSNavigation(t, s, "implementation", a("perform() } run"), d("perform(): number { return super"))
			checkTSNavigation(t, s, "implementation", a("perform() } }\n"),
				a("perform(): number"), tsPoint(child, leaf, "perform(): number"))
		})
	}
}

func TestTypeScriptImplementationDirectImports(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write := tsGraphWriter(t, root)
	var load strings.Builder
	for i := range tsFileLimit {
		write(fmt.Sprintf("lib/noise%d.ts", i), "export {}")
		fmt.Fprintf(&load, "import './noise%d';\n", i)
	}
	write("lib/load.ts", load.String())
	const api = "export class Item {}\nexport function run() {}"
	const main = "import './lib/load'; import {Item, run} from './lib/api'; new Item(); run()"
	lib := write("lib/api.ts", api)
	app := write("main.ts", main)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Text: main, Version: 1}})
	checkTSNavigation(t, s, "implementation", tsPoint(app, main, "Item()"), tsPoint(lib, api, "Item"))
	checkTSNavigation(t, s, "implementation", tsPoint(app, main, "run()"), tsPoint(lib, api, "run"))
}

func TestTypeScriptSuperNavigation(t *testing.T) {
	const model = `export class Base {
  constructor(name: string);
  constructor(id: number);
  constructor(value: string | number) {}
  protected perform(x: number): number;
  protected perform(x: string): string;
  protected perform(x: string | number) { return x }
}
export class Middle extends Base {}
export class Empty {}
export class Unrelated { missing() {} }`
	const main = `import {Base, Middle, Empty} from "./model";
class Direct extends Base {
  constructor() { super(0) }
  run() { return super.perform("value") }
  absent() { return super.missing() }
}
class Indirect extends Middle { constructor() { super("name") } }
class Implicit extends Empty { constructor() { super() } }
class Unbound extends MissingBase { constructor() { super(123) } }
class Root { run() { return super.absent() } }`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("model.ts", model)
	app := write("app.ts", main)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: main}})
	a := func(text string) tsNavigationPoint { return tsPoint(app, main, text) }
	d := func(text string) tsNavigationPoint { return tsPoint(lib, model, text) }

	// A constructor signature can come from an ancestor of the direct base.
	for _, method := range []string{"definition", "declaration"} {
		checkTSNavigation(t, s, method, a("super(0)"), d("Base {"), d("constructor(id:"))
		checkTSNavigation(t, s, method, a(`super("name")`), d("Middle extends"), d("constructor(name:"))
	}
	for _, method := range []string{"typeDefinition", "implementation"} {
		checkTSNavigation(t, s, method, a("super(0)"), d("Base {"))
		checkTSNavigation(t, s, method, a(`super("name")`), d("Middle extends"))
	}
	for _, method := range []string{"definition", "declaration", "typeDefinition", "implementation"} {
		checkTSNavigation(t, s, method, a("super()"), d("Empty {"))
		checkTSNavigation(t, s, method, a("super.perform"), d("Base {"))
		checkTSNavigation(t, s, method, a("super.missing"), d("Base {"))
		for _, token := range []string{"missing()", "super(123)", "super.absent", "absent() } }"} {
			checkTSNavigation(t, s, method, a(token))
		}
	}
	// TypeScript distinguishes the selected signature, method body and
	// symbol's value declaration at the member name of a super call.
	call := a(`perform("value")`)
	checkTSNavigation(t, s, "definition", call, d("perform(x: string):"))
	checkTSNavigation(t, s, "typeDefinition", call, d("perform(x: string |"))
	checkTSNavigation(t, s, "implementation", call, d("perform(x: number):"))
}

func TestJavaScriptSuperNavigation(t *testing.T) {
	const model = `export class Base { constructor(x) {} run() {return 1} }`
	const main = `import {Base} from "./model";
class Child extends Base { constructor() { super(0) } run() { return super.run() } }`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("model.js", model)
	app := write("app.js", main)
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	a := func(text string) tsNavigationPoint { return tsPoint(app, main, text) }
	d := func(text string) tsNavigationPoint { return tsPoint(lib, model, text) }
	checkTSNavigation(t, s, "definition", a("super(0)"), d("Base {"), d("constructor("))
	for _, method := range []string{"definition", "typeDefinition", "implementation"} {
		checkTSNavigation(t, s, method, a("super.run"), d("Base {"))
		checkTSNavigation(t, s, method, a("run() } }"), d("run()"))
	}
}

func TestJavaScriptSuperRequireBinding(t *testing.T) {
	for _, tc := range []struct{ name, export, imported string }{
		{"direct", "module.exports = Base", "const Base = require('./base');"},
		{"destructured", "exports.Base = Base", "const {Base} = require('./base');"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const child = "class Child extends Base { constructor() { super(0) } run() { return super.run() } }"
			model := "class Base { constructor(v) {} run() {return 0} }\n" + tc.export
			main := tc.imported + "\n" + child
			shadow := "function make(require) {\n" + main + "\nreturn Child }"
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			lib := write("base.js", model)
			app := write("child.js", main)
			s := tsSession(t, root, "javascript")
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: main}})
			a := func(text string) tsNavigationPoint { return tsPoint(app, main, text) }
			d := func(text string) tsNavigationPoint { return tsPoint(lib, model, text) }
			checkTSNavigation(t, s, "definition", a("super(0)"), d("Base {"), d("constructor("))
			for _, method := range []string{"definition", "typeDefinition", "implementation"} {
				checkTSNavigation(t, s, method, a("super.run"), d("Base {"))
				checkTSNavigation(t, s, method, a("run() } }"), d("run()"))
			}
			change := params{Document: document{URI: app, Version: 2}}
			change.Changes = []struct {
				Text string `json:"text"`
			}{{shadow}}
			s.changeDocument("textDocument/didChange", change)
			for _, method := range []string{"definition", "typeDefinition", "implementation"} {
				for _, token := range []string{"super(0)", "super.run", "run() } }"} {
					checkTSNavigation(t, s, method, tsPoint(app, shadow, token))
				}
			}
		})
	}
}

func TestTypeScriptConstructorDeclarationTargets(t *testing.T) {
	const source = `export class Example {
  constructor(value: string)
  constructor(value: number)
  constructor(value: number | string) {}
}
export declare class External {
  constructor(name: string)
  constructor(id: number)
}`
	root := t.TempDir()
	app := tsGraphWriter(t, root)("model.ts", source)
	s := tsSession(t, root)
	s.ctx = t.Context()
	pos := func(text string) tsNavigationPoint { return tsPoint(app, source, text) }
	for _, method := range []string{"definition", "declaration", "typeDefinition"} {
		for _, token := range []string{"constructor(value: string)", "constructor(value: number)"} {
			checkTSNavigation(t, s, method, pos(token), pos("constructor(value: number |"))
		}
		checkTSNavigation(t, s, method, pos("constructor(name:"), pos("constructor(id:"))
	}
}

func TestTypeScriptNamespaceAlias(t *testing.T) {
	const source = "export class Item {}"
	const use = `import /* 🌿 */ * as NS from './model'
import * as Other from './model'
const lib = NS;
const obj = new Other.Item()
function local(NS) {return NS.Item}`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("model.ts", source)
	app := write("use.ts", use)
	s := tsSession(t, root, "typescript")
	s.ctx = t.Context()
	at := func(text string) tsNavigationPoint { return tsPoint(app, use, text) }
	for _, method := range []string{"definition", "declaration"} {
		checkTSNavigation(t, s, method, at("NS;"), at("NS from"))
		checkTSNavigation(t, s, method, at("Other.Item"), at("Other from"))
		checkTSNavigation(t, s, method, at("Other from"), tsNavigationPoint{uri: lib})
		checkTSNavigation(t, s, method, at("Item()"), tsPoint(lib, source, "Item"))
		checkTSNavigation(t, s, method, at("NS.Item"), at("NS)"))
	}
	checkTSNavigation(t, s, "typeDefinition", at("NS;"), tsNavigationPoint{uri: lib})
	checkTSNavigation(t, s, "typeDefinition", at("Other.Item"), tsNavigationPoint{uri: lib})
}
