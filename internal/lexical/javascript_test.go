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
	for _, tc := range []struct{ name, lib, code string }{
		{"independent names", "exports.@scale=n=>n*2; const scale = n=>0;", direct},
		{"object method", "module.exports={ @scale(n) {return n*2} };", direct},
		{"object function", "module.exports={ @scale: n=>n*2 };", direct},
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
