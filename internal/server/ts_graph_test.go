package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestTypeScriptCallSelectsOverload(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "lib.ts")
	const declarations = `export function pick(x: string): string;
export function pick(x: number): number;
export function pick(x: string | number) { return x; }`
	const caller = `import { pick as choose } from "./lib";
const x = choose(42);
const y = choose("x");`
	if err := os.WriteFile(lib, []byte(declarations), 0600); err != nil {
		t.Fatal(err)
	}
	s := tsSession(t, root)
	doc := document{URI: fileURI(filepath.Join(root, "caller.ts")), Version: 1, Text: caller}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	for _, scenario := range []struct {
		call string
		line uint32
	}{{"choose(42)", 1}, {`choose("x")`, 0}} {
		p := params{Document: doc, Position: syntax.Positions([]byte(caller))(strings.Index(caller, scenario.call))}
		reply, err := s.query(request{Method: "textDocument/definition"}, p)
		if err != nil {
			t.Fatal(err)
		}
		sites := reply.([]protocol.Location)
		if len(sites) != 1 || sites[0].URI != fileURI(lib) || sites[0].Range.Start.Line != scenario.line {
			t.Errorf("%s: %v", scenario.call, sites)
		}
	}
}

func TestTypeScriptLargeGraphReadOnlyNavigation(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	// A deep, unrelated first import must not hide the receiver type.
	for i := 0; i < tsFileLimit+8; i++ {
		write(fmt.Sprintf("side%03d.ts", i), fmt.Sprintf("import './side%03d'; export {};", i+1))
	}
	const target = "export interface User { score: number }"
	const main = "import './side000';\nimport type { User } from './model';\nexport function run(u: User) { return u.score }"
	decl := write("model.ts", target)
	second := write("alt.ts", main)
	write("different.ts", "export function read(u: {score: string}) { return u.score }")
	doc := document{URI: write("main.ts", main), Version: 1, Text: main}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	p := params{Document: doc, Position: syntax.Positions([]byte(main))(strings.Index(main, "score"))}
	sites := func(method string) []protocol.Location {
		t.Helper()
		reply, err := s.query(request{Method: "textDocument/" + method}, p)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := reply.([]protocol.Location)
		return r
	}
	if got := sites("definition"); len(got) != 1 || got[0].URI != decl {
		t.Fatal("missing direct target", got)
	}
	got := sites("references")
	for _, uri := range []string{doc.URI, second} {
		if len(got) != 2 || !slices.ContainsFunc(got, func(loc protocol.Location) bool { return loc.URI == uri }) {
			t.Fatal("unexpected references", got)
		}
	}
	p.NewName = "points"
	if reply, err := s.query(request{Method: "textDocument/rename"}, p); err == nil && reply != nil {
		t.Fatal("incomplete rename accepted", reply)
	}
	p.NewName = ""
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: decl, Version: 1, Text: "export interface User { other: number }"}})
	if got := sites("definition"); len(got) != 0 {
		t.Fatal("stale target", got)
	}
	s.changeDocument("textDocument/didChange", params{Document: document{URI: decl, Version: 2}, Changes: []struct {
		Text string `json:"text"`
	}{{Text: "\n" + target}}})
	if got := sites("definition"); len(got) != 1 || got[0].URI != decl || got[0].Range.Start.Line != 1 {
		t.Fatal("changed target", got)
	}
}

// If the class is gone, TypeScript can recover a generic call by returning
// the constraint. Its dispose() is not a definition of the deleted method.
func TestTypeScriptDeletedConstructorDoesNotResolveToConstraint(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	lib := write("widget.ts", "export class Widget { dispose() {} }")
	write("unrelated.ts", "export class Other { dispose() {} }")
	const src = `import { Widget } from "./widget";
interface Base { dispose(): void }
declare function make<T extends Base>(ctor: new() => T): T;
const value = make(Widget);
value.dispose();`
	doc := document{URI: write("main.ts", src), Version: 1, Text: src}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	p := params{Document: doc, Position: syntax.Positions([]byte(src))(strings.LastIndex(src, "dispose"))}
	check := checkTSGraphDefinition(t, s, p)
	check(lib)
	opened := document{URI: lib, Version: 1, Text: "export class Renamed { dispose() {} }"}
	s.changeDocument("textDocument/didOpen", params{Document: opened})
	check("")
	s.changeDocument("textDocument/didClose", params{Document: opened})
	check(lib)
}

func TestTypeScriptTransitiveMemberBeforeLargeBarrel(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	var barrel strings.Builder
	for i := 0; i < tsFileLimit+1; i++ {
		write(fmt.Sprintf("noise%d.ts", i), fmt.Sprintf("export interface Other%d { finish(): number }", i))
		fmt.Fprintf(&barrel, "export * from './noise%d';\n", i)
	}
	write("barrel.ts", barrel.String())
	write("model.ts", `import { Transform } from "./transform"; export interface Model { applyTransform(): Transform; }`)
	write("transform.ts", `import { Block } from "./block"; export interface Transform { asBlock(): Block; }`)
	want := write("block.ts", `export interface Block { finish(): string; }`)
	const main = `import "./barrel";
import type { Model } from "./model";
declare const model: Model;
model.applyTransform().asBlock().finish();`
	doc := document{URI: write("app.ts", main), Version: 1, Text: main}
	s := tsSession(t, root)
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	p := params{Document: doc, Position: syntax.Positions([]byte(main))(strings.Index(main, "finish"))}
	check := checkTSGraphDefinition(t, s, p)
	check(want)
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: want, Version: 1, Text: "export interface Block { other(): string; }"}})
	check("")
}

func tsGraphWriter(t testing.TB, root string) func(string, string) string {
	return func(name, source string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		return fileURI(path)
	}
}

func checkTSGraphDefinition(t *testing.T, s *session, p params) func(string) {
	return func(want string) {
		t.Helper()
		r, err := s.query(request{Method: "textDocument/definition"}, p)
		if err != nil {
			t.Fatal(err)
		}
		sites, _ := r.([]protocol.Location)
		if want == "" && len(sites) == 0 || len(sites) == 1 && sites[0].URI == want && want != "" {
			return
		}
		t.Fatalf("expected %q, got %v", want, sites)
	}
}
