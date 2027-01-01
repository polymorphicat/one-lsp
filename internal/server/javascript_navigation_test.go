package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestJavaScriptCheckedNavigation(t *testing.T) {
	const model = `export class Tool {}
export class Pen extends Tool { draw(n) { return n } }`
	const red = `import {Pen as Marker} from "./api.js"
export class Red extends Marker { draw(n) { return n + 1 } }`
	const blue = `import {Pen} from "./api.js"
export class Blue extends Pen { draw(n) { return n + 2 } }`
	const noise = `import {Tool} from "./api.js"
export class Pen extends Tool { draw(n) {return n} wipe(n) {return n} }
new Pen().draw(3)`
	const caller = `import {Pen} from "./api.js"
/** @param {Pen} brush */
export function use(brush) {
  const x = /* 🌱 */ brush.draw(1)
  return x + brush.draw(2)
}`
	for _, padding := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(padding), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			write("jsconfig.json", `{"compilerOptions":{"allowJs":true,"checkJs":true,"target":"ES2020","module":"ESNext"},"include":["*.js"]}`)
			lib := write("api.js", model)
			one := write("red.js", red)
			two := write("blue.js", blue)
			write("noise.js", noise)
			app := write("caller.js", caller)
			for i := range padding {
				write(fmt.Sprintf("other%d.js", i), "export {}")
			}
			s := tsSession(t, root, "javascript")
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: caller}})
			a := func(text string) tsNavigationPoint { return tsPoint(app, caller, text) }
			d := func(text string) tsNavigationPoint { return tsPoint(lib, model, text) }
			arg, doc, use, again := a("brush)"), a("brush */"), a("brush.draw(1)"), a("brush.draw(2)")
			call, next, base := a("draw(1)"), a("draw(2)"), d("draw(n)")
			first, second := tsPoint(one, red, "draw(n)"), tsPoint(two, blue, "draw(n)")
			for _, method := range []string{"definition", "declaration"} {
				checkTSNavigation(t, s, method, call, base)
				checkTSNavigation(t, s, method, use, arg)
				checkTSNavigation(t, s, method, doc, arg)
			}
			checkTSNavigation(t, s, "definition", a("x +"), a("x ="))
			checkTSNavigation(t, s, "definition", a("Pen} from"), d("Pen extends"))
			checkTSNavigation(t, s, "definition", a("Pen} brush"), d("Pen extends"))
			checkTSNavigation(t, s, "typeDefinition", use, d("Pen extends"))
			checkTSNavigation(t, s, "references", arg, doc, use, again)
			for _, target := range []tsNavigationPoint{base, call} {
				checkTSNavigation(t, s, "implementation", target, base, first, second)
				checkTSNavigation(t, s, "references", target, call, next, first, second)
			}
			checkTSNavigation(t, s, "implementation", first, first)
			checkTSNavigation(t, s, "references", first, call, next, base, second)

			replace := func(version int, body string) {
				change := params{Document: document{URI: app, Version: version}}
				change.Changes = []struct {
					Text string `json:"text"`
				}{{body}}
				s.changeDocument("textDocument/didChange", change)
			}
			replace(2, strings.Replace(caller, "draw(1)", "wipe(1)", 1))
			for _, method := range []string{"definition", "declaration", "typeDefinition", "implementation"} {
				checkTSNavigation(t, s, method, call)
			}
			checkTSNavigation(t, s, "references", base, next, first, second)
			replace(3, caller)
			checkTSNavigation(t, s, "definition", call, base)
			checkTSNavigation(t, s, "references", base, call, next, first, second)
		})
	}
}

func TestJavaScriptDocumentedParameters(t *testing.T) {
	const body = `const external = "outside"
/** @param {number} value */
function outer(value) {
  /** @param {number} value */
  function inner(value) {return value + 1}
  return value + 2
}
/** @param {number} [value] */
const scale = value => value * 3
class Counter {
  /** @param {number} count */
  add(count) {return count + 1}
}
/** @param {string} external */
function mismatch(actual) {return actual}
// @param {string} actual
const text = "@param {number} value"`
	root := t.TempDir()
	uri := tsGraphWriter(t, root)("main.js", body)
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	at := func(text string) tsNavigationPoint { return tsPoint(uri, body, text) }
	for _, probe := range []struct{ doc, arg, use string }{
		{"value */\nfunction outer", "value) {\n", "value + 2"},
		{"value */\n  function inner", "value) {return", "value + 1"},
		{"value]", "value =>", "value * 3"},
		{"count */", "count)", "count + 1"},
	} {
		checkTSNavigation(t, s, "definition", at(probe.doc), at(probe.arg))
		checkTSNavigation(t, s, "references", at(probe.arg), at(probe.doc), at(probe.use))
	}
	checkTSNavigation(t, s, "definition", at("external */"))
	checkTSNavigation(t, s, "references", at("actual)"), at("actual}"))
	checkTSNavigation(t, s, "definition", at("actual\nconst text"))
}

func TestJavaScriptClassAliasesAndAccessors(t *testing.T) {
	const api = `export class Base {
  constructor(n) { this.n = n }
  run() { return 1 }
  get count() {return this.n}
  set count(n) {this.n = n}
  get readonly() {return this.n}
}
export class Other {run() {return 3} get count() {return 9}}
export function read() {return 1}
export const increment = () => 2`
	const caller = `import {Base as Brush} from "./api.js"
export class Leaf extends Brush { run() {return 2} }
const item = new Brush(1)
const leaf = new Leaf(2)
item.count = item.readonly
item.run()
leaf.run()`
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("api.js", api)
	app := write("caller.js", caller)
	write("decoy.js", `export class Base { constructor() {} run() {} get count() {return 0} }`)
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: caller}})
	a := func(text string) tsNavigationPoint { return tsPoint(app, caller, text) }
	d := func(text string) tsNavigationPoint { return tsPoint(lib, api, text) }
	base, ctor := d("Base {"), d("constructor(n)")
	for _, method := range []string{"definition", "declaration"} {
		checkTSNavigation(t, s, method, a("Brush(1)"), base, ctor)
		checkTSNavigation(t, s, method, a("Leaf(2)"), a("Leaf extends"), ctor)
		checkTSNavigation(t, s, method, a("count ="), d("count()"), d("count(n)"))
		checkTSNavigation(t, s, method, a("readonly\n"), d("readonly()"))
		checkTSNavigation(t, s, method, a("Brush} from"), base)
	}
	checkTSNavigation(t, s, "typeDefinition", a("Brush(1)"), ctor)
	checkTSNavigation(t, s, "typeDefinition", a("Leaf(2)"), a("Leaf extends"))
	for _, token := range []string{"constructor(n)", "run()", "read()", "increment ="} {
		checkTSNavigation(t, s, "typeDefinition", d(token), d(token))
	}
	// Import declarations and imported alias identifiers have no body.
	checkTSNavigation(t, s, "implementation", base, base, a("Leaf extends"))
	checkTSNavigation(t, s, "implementation", d("run()"), d("run()"), a("run() {"))
	checkTSNavigation(t, s, "implementation", a("Brush} from"), a("Leaf extends"))
	checkTSNavigation(t, s, "implementation", a("Brush(1)"), a("Leaf extends"))
}

func TestJavaScriptObjectExportTypes(t *testing.T) {
	const model = "class Base { run() {return 1} }\nclass Other { run() {return 2} }\n"
	const exported = "module.exports = {Base}"
	const imported = "const {Base} = require('./api')"
	const body = "\n/** @param {Base} tool */\nfunction invoke(tool) { return tool.run() }"
	for _, tc := range []struct {
		name, export, binding string
		valid                 bool
	}{
		{"shorthand", exported, imported, true},
		{"namespace", exported, "const NS = require('./api')", true},
		{"namespaceShadow", exported, "function scope(require) {\nconst NS = require('./api')", false},
		{"namespaceDeleted", exported, "delete require('./api').Base; const NS = require('./api')", false},
		{"namespaceSpread", "module.exports = {Base, ...unknown}", "const NS = require('./api')", false},
		{"explicit", "module.exports = {Base: Base}", imported, true},
		{"pair", "module.exports = {Base, Other}", imported, true},
		{"property", exported, "const Base = require('./api').Base", true},
		{"propertyAlias", exported, "const Brush = require('./api').Base", true},
		{"propertyReassigned", exported, "let Base = require('./api').Base; if (flag) Base = Other", false},
		{"propertyDeleted", exported, "delete require('./api').Base; const Base = require('./api').Base", false},
		{"propertySpread", "module.exports = {Base, ...unknown}", "const Base = require('./api').Base", false},
		{"propertyShadowed", exported, "function scope(require) {\nconst Base = require('./api').Base", false},
		{"propertyChanged", exported, "const Base = require('./api').Base; Base.prototype.run = other", false},
		{"renamed", exported, "const {Base: Brush} = require('./api')", true},
		{"alias", "let Alias = Base; if (flag) Alias = Other; module.exports = {Base: Alias}", imported, false},
		{"missing", "module.exports = {Base: unknown}", imported, false},
		{"duplicate", "module.exports = {Base, Base: Other}", imported, false},
		{"spread", "module.exports = {Base, ...unknown}", imported, false},
		{"computed", "module.exports = {Base, [key]: Other}", imported, false},
		{"conditional", "if (flag) module.exports = {Base}", imported, false},
		{"replaced", exported + "; module.exports = {}", imported, false},
		{"changed", exported + "; module.exports.Base = Other", imported, false},
		{"shadowedModule", "const module = {exports:{}}; " + exported, imported, false},
		{"shadowedRequire", exported, "function scope(require) {\n" + imported, false},
		{"reassigned", exported, "let {Base} = require('./api'); if (flag) Base = Other", false},
		{"deleted", exported, "delete require('./api').Base; " + imported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			active := tc.binding + body
			if tc.name == "renamed" || tc.name == "propertyAlias" {
				active = strings.Replace(active, "@param {Base}", "@param {Brush}", 1)
			}
			namespace := strings.HasPrefix(tc.name, "namespace")
			if namespace {
				active = strings.Replace(active, "@param {Base}", "@param {NS.Base}", 1)
			}
			if strings.HasPrefix(tc.binding, "function scope(") {
				active += "\n}"
			}
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			lib := write("api.js", model+tc.export)
			app := write("caller.js", active)
			write("noise.js", model+exported)
			s := tsSession(t, root, "javascript")
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: app, Version: 1, Text: active}})
			call := tsPoint(app, active, "run()")
			value := tsPoint(app, active, "tool.run")
			method := tsPoint(lib, model, "run()")
			var callTargets, valueTargets []tsNavigationPoint
			if tc.valid {
				callTargets = append(callTargets, method)
				valueTargets = append(valueTargets, tsPoint(lib, model, "Base {"))
			}
			for _, operation := range []string{"definition", "declaration", "typeDefinition", "implementation"} {
				checkTSNavigation(t, s, operation, call, callTargets...)
			}
			if namespace {
				var targets []tsNavigationPoint
				if tc.valid {
					targets = append(targets, tsNavigationPoint{uri: lib})
				}
				for _, operation := range []string{"definition", "declaration", "typeDefinition"} {
					checkTSNavigation(t, s, operation, tsPoint(app, active, "NS.Base}"), targets...)
				}
			}
			if tc.name == "propertyChanged" {
				// Changing a method leaves the identity of its class intact.
				valueTargets = append(valueTargets, tsPoint(lib, model, "Base {"))
			}
			checkTSNavigation(t, s, "typeDefinition", value, valueTargets...)
			if tc.name == "propertyAlias" {
				checkTSNavigation(t, s, "typeDefinition", tsPoint(app, active, "Brush}"), valueTargets...)
				checkTSNavigation(t, s, "references", call, call)
			}
			if tc.valid {
				checkTSNavigation(t, s, "references", method, call)
			} else {
				checkTSNavigation(t, s, "references", method)
			}
		})
	}
}

func TestJavaScriptNamespaceType(t *testing.T) {
	const model = "export class Base {run() {return 1}}"
	const active = "import * as NS from './api.js'\n/** @param {NS.Base} item */\nfunction use(item) {return item.run()}"
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("api.js", model)
	app := write("caller.js", active)
	s := tsSession(t, root, "javascript")
	s.ctx = t.Context()
	for _, method := range []string{"definition", "declaration"} {
		checkTSNavigation(t, s, method, tsPoint(app, active, "NS.Base}"), tsPoint(app, active, "NS from"))
		checkTSNavigation(t, s, method, tsPoint(app, active, "NS from"), tsNavigationPoint{uri: lib})
	}
	checkTSNavigation(t, s, "typeDefinition", tsPoint(app, active, "NS.Base}"), tsNavigationPoint{uri: lib})
	checkTSNavigation(t, s, "definition", tsPoint(app, active, "run()"), tsPoint(lib, model, "run()"))
}
