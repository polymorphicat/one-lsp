package lexical

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestJavaScriptImportIdentity(t *testing.T) {
	const direct = "const api = require('./helper'); api.@scale(7);"
	const call = "const fn = require('./helper'); @fn(7);"
	const helper = "exports.scale = n => n*2;"
	const marker = `"use strict"; Object.defineProperty(exports, "__esModule", { value: true });`
	const slots = "exports.flag = exports.scale = void 0;"
	for _, tc := range []struct{ name, lib, code string }{
		{"independent names", "exports.@scale=n=>n*2; const scale = n=>0;", direct},
		{"object method", "module.exports={ @scale(n) {return n*2} };", direct},
		{"object function", "module.exports={ @scale: n=>n*2 };", direct},
		{"inline require", "module.exports.@scale = async function(){};", "require('./helper').@scale(7);"},
		{"inline shorthand", "function @twice(){} module.exports = { scale:twice };", "require('./helper').@scale(7);"},
		{"inline named alias", "function @twice(){} module.exports.scale=twice;", "const @fn = require('./helper').scale; fn(7);"},
		{"inline property", "exports.@scale=n=>n*2;", "const fn = require('./helper').@scale; fn(7);"},
		{"inline call", "exports.@scale=n=>n*2;", "const fn = require('./helper').scale; @fn(7);"},
		{"explicit default", "exports.@default=n=>n*2;", "const fn = require('./helper').default; @fn(7);"},
		{"missing default", "module.exports = n=>n*2;", "const fn = require('./helper').default; @fn(7);"},
		{"shadowed inline require", helper, "function f(require) { require('./helper').@scale(7); }"},
		{"rebound inline require", helper, "require=custom; require('./helper').@scale(7);"},
		{"dynamic inline require", helper, "const name = './helper'; require(name).@scale(7);"},
		{"nested inline require", helper, "require('./helper').other.@scale(7);"},
		{"inline assignment", helper, "require('./helper').@scale = () => 0;"},
		{"inline overwrite", helper, "require('./helper').scale=0; require('./helper').@scale(7);"},
		{"inline delete", helper, "delete require('./helper.js').scale; const fn = require('./helper').@scale; fn(7);"},
		{"inline alias overwrite", helper, "const api=require('./helper'); api.scale=0; require('./helper').@scale(7);"},
		{"inline alias delete", helper, "delete require('./helper').scale; " + direct},
		{"inline bulk mutation", helper, "Object.assign(require('./helper'),source); require('./helper').@scale(7);"},
		{"unrelated inline write", "exports.@scale=n=>n*2;", "require('./helper').label=''; require('./helper').@scale(7);"},
		{"named class", "module.exports=class @C {};", call},
		{"named function", "module.exports=function @run() {};", call},
		{"unbound export", helper, "const api = require('./helper'); function f() { return @scale(7) }"},
		{"wrong receiver", helper, "const api = require('./helper'); const other = {}; other.@scale(7);"},
		{"empty module", "", call},
		{"named only", helper, call},
		{"ES imports CJS", "module.exports = function @fn(){}", "import fn from './helper'; @fn();"},
		{"CJS default property", "module.exports = function fn(){}", "const api=require('./helper'); api.@default()"},
		{"default property", "exports.default = n => 2*n;", call},
		{"overwritten", helper + " module.exports = {};", direct},
		{"detached exports", "module.exports = {}; " + helper, direct},
		{"explicit exports", "module.exports = {}; module.exports.@scale = n=>n*2;", direct},
		{"local exports", "const exports = {}; " + helper, direct},
		{"local module", "const module = {exports:{}}; module.exports.scale = n=>n*2;", direct},
		{"local require", helper, "function f(require){ " + direct + " }"},
		{"later local require", helper, "function f(){ " + direct + " function require() {} }"},
		{"unrelated require", "exports.@scale = n=>n*2;", "function f(require){} " + direct},
		{"function var", helper, "const api=require('./helper'); function f(){ if (true) {var api={};} api.@scale(7); }"},
		{"block variable", "exports.@scale = n=>n*2;", "const api=require('./helper'); function f(){ if (true) {let api={};} api.@scale(7); }"},
		{"assigned require", helper, "let api = require('./helper'); api = {}; api.@scale(7);"},
		{"conditional", "if (ok) " + helper, direct},
		{"conditional replacement", helper + " if (reset) {module.exports={};}", direct},
		{"deleted", helper + " delete module.exports.scale;", direct},
		{"computed overwrite", helper + " exports['scale'] = undefined;", direct},
		{"mutating call", helper + " Object.assign(module.exports, obj);", direct},
		{"dynamic property", helper + " Object.defineProperty(exports,'scale',{get(){}});", direct},
		{"transpiled function", marker + " exports.scale = scale; function @scale(n) {return n*2}", direct},
		{"transpiled destructuring", marker + slots + " exports.scale = scale; function @scale(){}", "const {scale: compute} = require('./helper'); @compute(7)"},
		{"static metadata", "Object.defineProperty(module.exports, 'version', {value:'1'}); exports.@scale = n=>2*n;", direct},
		{"initialized slot", slots + " exports.@scale = n=>2*n;", direct},
		{"uninitialized slot", marker + slots, direct},
		{"shadowed metadata call", "const Object = custom;" + marker + helper, direct},
		{"hoisted metadata call", marker + helper + " function Object(){}", direct},
		{"computed descriptor", "Object.defineProperty(exports, key, {value:true});" + helper, direct},
		{"conflicting descriptor", "Object.defineProperty(exports, 'scale', {value:1});" + helper, direct},
		{"descriptor with side effects", "Object.defineProperty(exports, 'tag', {value:run()});" + helper, direct},
		{"non-initial slot write", helper + slots, direct},
		{"conditional slot", "if(ok) " + slots + helper, direct},
		{"replaced after metadata", marker + helper + " module.exports={};", direct},
		{"deleted from alias", helper, "const api=require('./helper');delete api.scale;api.@scale(7)"},
		{"broken module", helper + " const x=;", direct},
		{"broken caller", helper, direct + " const x=;"},
		{"unrelated assignment", "const a={};a.scale=1; exports.@scale=n=>n*2;", direct},
		{"rebound require", helper, "require=custom;" + direct},
		{"const alias", "exports.@scale=n=>n*2;", "const api=require('./helper');const a=api;const b=a;b.@scale(7)"},
		{"independent mutation", "exports.@scale=n=>n*2;", "const api=require('./helper');api.label='sample';api.@scale(7)"},
		{"independent alias mutation", "exports.@scale=n=>n*2;", "const api=require('./helper');const a=api;delete api.label;a.@scale(7)"},
		{"alias owner mutation", helper, "const api=require('./helper');const a=api;delete a.scale;api.@scale(7)"},
		{"alias mutation", helper, "const api=require('./helper');const a=api;delete api.scale;a.@scale(7)"},
		{"intrinsic tag", "export function link(){}", "import {link} from './helper'; const el = <@link/>;"},
		{"component", "export function @Link(){}", "import {Link} from './helper'; const el = <@Link/>;"},
		{"prop name", "export const color='green';", "import {color} from './helper'; const el = <a @color={color}/>;"},
		{"prop expression", "export const @color='green';", "import {color} from './helper'; const el = <a color={@color}/>;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			idx := New(root)
			file := func(name, text string) string {
				uri := protocol.FileURI(filepath.Join(root, name))
				if err := idx.Update(uri, []byte(strings.Replace(text, "@", "", 1))); err != nil {
					t.Fatal(err)
				}
				return uri
			}
			file("unrelated.js", "exports.scale = () => false;")
			lib := file("helper.js", tc.lib)
			use := file("view.jsx", tc.code)
			pos := func(text string) protocol.Position { return syntax.Positions([]byte(text))(strings.Index(text, "@")) }
			got := idx.Definition(use, pos(tc.code))
			if !strings.Contains(tc.lib, "@") {
				if len(got) > 0 {
					t.Fatalf("invalid target: %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != pos(tc.lib) {
				t.Fatalf("target %v, want %v", got, pos(tc.lib))
			}
			refs := idx.References(context.Background(), lib, pos(tc.lib), false)
			if !slices.ContainsFunc(refs, func(l protocol.Location) bool { return l.URI == use && l.Range.Start == pos(tc.code) }) {
				t.Fatal("missing caller", refs)
			}
			file("helper.js", "")
			if got := idx.Definition(use, pos(tc.code)); len(got) > 0 {
				t.Fatalf("stale target %v", got)
			}
		})
	}
}

func TestJavaScriptLocalAndExportScopes(t *testing.T) {
	const uri = "file:///test/helper.js"
	for _, text := range []string{
		"const @scale=()=>0; exports.scale=()=>1; scale();",
		"delete require('./other.js').scale; const @scale = require('./other').scale; scale();",
		"let @scale=require('./other').scale; scale = () => 0; scale();",
		"const {scale}=require('./other'); const f=function @scale(){ return scale(); };",
		"const {scale}=require('./other'); const f=class @scale { clone(){return new scale();} };",
	} {
		idx := New()
		src := strings.Replace(text, "@", "", 1)
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		pos := syntax.Positions([]byte(src))
		got := idx.Definition(uri, pos(strings.LastIndex(src, "scale")))
		if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != pos(strings.Index(text, "@")) {
			t.Errorf("source %q, got %v", text, got)
		}
	}
}

func TestCommonJSPropertyIdentity(t *testing.T) {
	const lib = "file:///src/helper.js"
	const use = "file:///src/app.js"
	const source = `"use strict";
Object.defineProperty(exports, "__esModule", {value:true});
exports.flag = exports.scale = void 0;
function twice() {}
exports.scale = twice;
exports.flag = 42;`
	const client = `const {scale} = require('./helper');
const {scale: fn} = require('./helper');
const named = require('./helper').scale;
scale(); fn(); named();
module.exports = {};`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{lib: source, use: client}, cached)
		for _, q := range []struct {
			line, char uint32
			key        bool
		}{{0, 7, true}, {1, 7, true}, {1, 14, false}, {2, 34, false}, {3, 0, false}, {3, 9, false}, {3, 15, false}} {
			at := protocol.Position{Line: q.line, Character: q.char}
			got := idx.Definition(use, at)
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != (protocol.Position{Line: 3, Character: 9}) {
				t.Fatalf("cached=%v at=%v declaration=%v", cached, at, got)
			}
			display, key := idx.CommonJSPropertyRange(protocol.FilePath(use), at, got[0])
			if key != q.key || key && display.Start != (protocol.Position{Line: 4, Character: 8}) {
				t.Fatalf("cached=%v at=%v key=%v display=%v", cached, at, key, display)
			}
			refs := idx.References(t.Context(), use, at, false)
			if len(refs) != 11 || !slices.ContainsFunc(refs, func(r protocol.Location) bool {
				return r.URI == lib && r.Range.Start == (protocol.Position{Line: 2, Character: 23})
			}) {
				t.Fatalf("cached=%v at=%v refs=%v", cached, at, refs)
			}
		}
		refs := idx.References(t.Context(), lib, protocol.Position{Line: 5, Character: 8}, false)
		if len(refs) != 1 || refs[0].Range.Start != (protocol.Position{Line: 2, Character: 8}) {
			t.Fatalf("unlinked export slot: %v", refs)
		}
		for _, replacement := range []string{"module.exports = {}; module.exports.scale = n => n;", "exports.scale = n => n;"} {
			if err := idx.Update(lib, []byte(source+"\n"+replacement)); err != nil {
				t.Fatal(err)
			}
			at := protocol.Position{Character: 7}
			got := idx.Definition(use, at)
			if len(got) != 1 || got[0].Range.Start.Line != 6 {
				t.Fatalf("replacement: %v", got)
			}
			if span, ok := idx.CommonJSPropertyRange(protocol.FilePath(use), at, got[0]); ok {
				t.Fatalf("old property range %v survived overwrite", span)
			}
		}
	}
}
