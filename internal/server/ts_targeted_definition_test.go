package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// Through the editor request path, including lexical shortcuts and open overlays.
func checkTSDefinitionsAt(t *testing.T, s *session, doc document, call string, want ...protocol.Location) {
	t.Helper()
	offset := strings.Index(doc.Text, call)
	if offset < 0 {
		t.Fatalf("missing cursor %q", call)
	}
	p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(offset)}
	reply, err := s.query(request{Method: "textDocument/definition"}, p)
	if err != nil {
		t.Fatalf("%q: %v", call, err)
	}
	sites, ok := reply.([]protocol.Location)
	if !ok || len(sites) != len(want) {
		t.Fatalf("%q: got %v, want %v", call, reply, want)
	}
	for _, d := range want {
		if !slices.ContainsFunc(sites, func(l protocol.Location) bool { return l.URI == d.URI && l.Range.Start == d.Range.Start }) {
			t.Fatalf("%q: unexpected sites %v, want %v", call, sites, want)
		}
	}
}

func tsExpected(t *testing.T, uri, body, target string) protocol.Location {
	t.Helper()
	offset := strings.Index(body, target)
	if offset < 0 {
		t.Fatalf("missing target %q", target)
	}
	return protocol.Location{URI: uri, Range: protocol.Range{Start: syntax.Positions([]byte(body))(offset)}}
}

func TestTypeScriptDocumentedTargets(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const lib = `export class Score { static weights(){} }
export function watch(){}
export namespace watch { export const enabled=true; }`
	uri := write("scores.ts", lib)
	const main = `import { Score, watch } from "./scores";
/**
 * @see watch
 * Score examples: {@link Score.weights}
 * @see unknown
 */
export function use(){}
const example = "📚 {@link Score.weights}";
// @see watch
/** @see watch */
export function other(){}
`
	doc := document{URI: write("app.ts", main), Version: 1, Text: main}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	checkTSDefinitionsAt(t, s, doc, "Score.weights", tsExpected(t, uri, lib, "Score"))
	checkTSDefinitionsAt(t, s, doc, "weights}", tsExpected(t, uri, lib, "weights"))
	checkTSDefinitionsAt(t, s, doc, "watch\n *", tsExpected(t, uri, lib, "watch()"), tsExpected(t, uri, lib, "watch {"))
	checkTSDefinitionsAt(t, s, doc, "unknown")
	checkTSDefinitionsAt(t, s, doc, "Score.weights}\"")
	checkTSDefinitionsAt(t, s, doc, "watch\n/**")
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Version: 1, Text: "export class Other {}"}})
	checkTSDefinitionsAt(t, s, doc, "Score.weights")
	checkTSDefinitionsAt(t, s, doc, "watch\n *")
}

func TestTypeScriptUnionCallWithLibraryBranch(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	write("tsconfig.json", `{"compilerOptions":{"strict":true}}`)
	const lib = `export class URI { toString(){ return ""; } }
export class Alias { toString(){ return ""; } }`
	uri := write("uri.ts", lib)
	const src = `import { URI, Alias } from "./uri";
declare const path: string | URI | undefined;
declare const name: URI | string;
declare const anyPath: URI | Alias | string;
declare const builtins: string | number;
path?.toString(); // optional
name.toString(); // local first
anyPath.toString(); // both
builtins.toString(); // no workspace site`
	s := tsSession(t, root)
	doc := document{URI: write("app.ts", src), Text: src, Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	first := tsExpected(t, uri, lib, "toString")
	last := first
	// Both methods have identical bodies.
	last.Range.Start = syntax.Positions([]byte(lib))(strings.LastIndex(lib, "toString"))
	checkTSDefinitionsAt(t, s, doc, "toString(); // optional", first)
	checkTSDefinitionsAt(t, s, doc, "toString(); // local", first)
	checkTSDefinitionsAt(t, s, doc, "toString(); // both", first, last)
	checkTSDefinitionsAt(t, s, doc, "toString(); // no workspace")
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Version: 1, Text: "export class URI {}"}})
	checkTSDefinitionsAt(t, s, doc, "toString(); // optional")
}

func TestTypeScriptFixedCallbackResult(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const lib = `export interface Handle { release():void }
export declare function subscribe(listener:()=>void): Handle;
export declare function build<T extends Handle>(listener:()=>T): T;
export declare class Agent { constructor(listener:()=>void); release():void; }
export declare function choose(listener:()=>string): Agent;
export declare function choose(listener:()=>number): Handle;`
	uri := write("api.ts", lib)
	const src = `import { subscribe, build, Agent, choose } from "./api";
import { missing } from "absent";
const subscription=subscribe(()=>{missing()});
const object=new Agent(()=>{missing()});
const generic=build(()=>missing());
const ambiguous=choose(()=>missing());
subscription.release(); // fixed
object.release(); // constructed
generic.release(); // missing binding
ambiguous.release(); // overload`
	doc := document{URI: write("app.ts", src), Text: src, Version: 1}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	checkTSDefinitionsAt(t, s, doc, "release(); // fixed", tsExpected(t, uri, lib, "release():void }"))
	checkTSDefinitionsAt(t, s, doc, "release(); // constructed", tsExpected(t, uri, lib, "release():void;"))
	checkTSDefinitionsAt(t, s, doc, "release(); // missing")
	checkTSDefinitionsAt(t, s, doc, "release(); // overload")
}

// A large number of later imports can displace the types used by the first.
// Each decoy class has a method with the same name as the real target.
func TestTypeScriptReceiverAfterBroadImport(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	var imports strings.Builder
	for i := 0; i < tsFileLimit+40; i++ {
		write(fmt.Sprintf("noise%d.ts", i), fmt.Sprintf("export class Decoy%d { flush(){} }", i))
		fmt.Fprintf(&imports, "import { Decoy%d } from './noise%d';\n", i, i)
	}
	write("model.ts", `import { Parent } from "./parent"; export class Model extends Parent {}`)
	write("parent.ts", `import { Base } from "./base"; export class Parent extends Base {}`)
	write("factory.ts", `import { Model } from "./model"; export declare function fresh(): Model;`)
	write("provider.ts", `import { Model } from "./model"; export interface Provider{ provide(doc:Model):void; }`)
	write("register.ts", `import { Provider } from "./provider"; export declare function register(p:Provider):void;`)
	const lib = `export class Base { flush() {} }`
	uri := write("base.ts", lib)
	want := tsExpected(t, uri, lib, "flush")
	for _, test := range []struct{ name, binding, body string }{
		{"annotation", `import { Model } from "./model";`, `declare const model: Model; model.flush();`},
		{"callback", `import { register } from "./register";`, `register({ provide(doc) { doc.flush(); } });`},
		{"factory", `import { fresh } from "./factory";`, `const obj=fresh(); obj.flush();`},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := test.binding + "\n" + imports.String() + test.body
			doc := document{URI: write("main.ts", src), Text: src, Version: 1}
			s := tsSession(t, root)
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			checkTSDefinitionsAt(t, s, doc, "flush()", want)
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: "export class Base { close() {} }", Version: 1}})
			checkTSDefinitionsAt(t, s, doc, "flush()")
			s.changeDocument("textDocument/didClose", params{Document: document{URI: uri}})
			checkTSDefinitionsAt(t, s, doc, "flush()", want)
		})
	}
}

func TestTypeScriptDocumentedReferences(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const lib = `export class Score { static weights(){} }
/** 📚 See {@link Score.weights} or {@linkcode Score}. */
export function use(){}
const example = "{@link Score.weights}";
// @see Score
/** @see Scoreboard */
export function another(){}
function scope(){
 class Score {}
 /** @see Score */
 function nested(){}
}
`
	uri := write("scores.ts", lib)
	const main = `import { Score } from "./scores"; new Score();`
	caller := write("app.ts", main)
	s := tsSession(t, root)
	s.ctx = t.Context()
	for _, doc := range []document{{URI: uri, Version: 1, Text: lib}, {URI: caller, Version: 1, Text: main}} {
		s.changeDocument("textDocument/didOpen", params{Document: doc})
	}
	for _, target := range []protocol.Location{tsExpected(t, uri, lib, "Score"), tsExpected(t, caller, main, "Score();")} {
		p := params{Document: document{URI: target.URI}, Position: target.Range.Start}
		result, err := s.query(request{Method: "textDocument/references"}, p)
		if err != nil {
			t.Fatal(err)
		}
		var starts []protocol.Position
		for _, loc := range result.([]protocol.Location) {
			if loc.URI == uri {
				starts = append(starts, loc.Range.Start)
			}
		}
		if !slices.Equal(starts, []protocol.Position{tsExpected(t, uri, lib, "Score.weights}").Range.Start, tsExpected(t, uri, lib, "Score}").Range.Start}) {
			t.Fatalf("unexpected local references at %+v: %+v", target, result)
		}
	}
}
