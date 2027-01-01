package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTypeScriptRelatedMethodReferences(t *testing.T) {
	const contract = "export interface Box { save(): void }"
	const parent = "import {Box} from './box'; export class Base implements Box { save() {} }"
	const child = "import {Base} from './base'; export class Child extends Base { override save() {super.save()} }"
	const use = "import {Box} from './box'; import {Child} from './child'; function run(x: Box) {x.save()} new Child().save()"
	const other = "export class Other { save() {} } new Other().save()"
	for _, count := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			for i := range count {
				write(fmt.Sprintf("noise%d.ts", i), "export {}")
			}
			box := write("box.ts", contract)
			base := write("base.ts", parent)
			sub := write("child.ts", child)
			app := write("use.ts", use)
			decoy := write("other.ts", other)
			s := tsSession(t, root)
			s.ctx = t.Context()
			type site struct {
				uri    string
				column uint32
			}
			decl := site{box, uint32(strings.Index(contract, "save"))}
			impl := site{base, uint32(strings.Index(parent, "save"))}
			override := site{sub, uint32(strings.Index(child, "save"))}
			super := site{sub, uint32(strings.LastIndex(child, "save"))}
			asBox := site{app, uint32(strings.Index(use, "save"))}
			asChild := site{app, uint32(strings.LastIndex(use, "save"))}
			unrelated := site{decoy, uint32(strings.Index(other, "save"))}
			otherUse := site{decoy, uint32(strings.LastIndex(other, "save"))}
			for _, tc := range []struct{ query, own site }{
				{decl, decl}, {impl, impl}, {override, override}, {super, impl},
				{asBox, decl}, {asChild, override}, {unrelated, unrelated}, {otherUse, unrelated},
			} {
				p := params{Document: document{URI: tc.query.uri}, Position: protocol.Position{Character: tc.query.column}}
				for _, include := range []bool{false, true, false} {
					want := map[site]bool{decl: true, impl: true, override: true, super: true, asBox: true, asChild: true}
					if tc.own == unrelated {
						want = map[site]bool{unrelated: true, otherUse: true}
					}
					if !include {
						delete(want, tc.own)
					}
					p.Context.IncludeDeclaration = include
					answer, e := s.query(request{Method: "textDocument/references"}, p)
					if e != nil {
						t.Fatal(e)
					}
					got := answer.([]protocol.Location)
					for _, loc := range got {
						pt := site{loc.URI, loc.Range.Start.Character}
						if loc.Range.Start.Line != 0 || !want[pt] {
							t.Fatalf("query %v include=%v unexpected %v in %v", tc.query, include, loc, got)
						}
						delete(want, pt)
					}
					if len(want) != 0 {
						t.Fatalf("query %v include=%v missing %v in %v", tc.query, include, want, got)
					}
				}
			}
		})
	}
}

func TestTypeScriptReferenceOverloads(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	const model = "export class Box {\n save(x: string): void;\n save(x: number): void;\n save(x: string|number) {}\n}"
	const client = "import { Box } from './box'; new Box().save(1)"
	box := write("box.ts", model)
	app := write("use.ts", client)
	s := tsSession(t, root)
	s.ctx = t.Context()
	for _, p := range []params{
		{Document: document{URI: app}, Position: protocol.Position{Character: uint32(strings.Index(client, "save"))}},
		{Document: document{URI: box}, Position: protocol.Position{Line: 2, Character: 1}},
	} {
		answer, err := s.query(request{Method: "textDocument/references"}, p)
		if err != nil {
			t.Fatal(err)
		}
		got := answer.([]protocol.Location)
		if len(got) != 1 || got[0].URI != app || got[0].Range.Start.Character != uint32(strings.Index(client, "save")) {
			t.Fatalf("selected declaration or overload in %v", got)
		}
	}
}

func TestTypeScriptImplicitObjectReferences(t *testing.T) {
	const model = `export interface Marker { id:number }
export class A implements Marker { id=1; toString(){return 'A'} }
export class C extends A { override toString(){return 'C'} }
export interface Named { toString():string }
export class Parent implements Named { toString(){return 'P'} }
export class Child extends Parent { override toString(){return 'Q'} }
export class Both implements Named,Marker { id=3; toString(){return 'R'} }`
	const decoy = `import { Marker } from './model';
export class Other implements Marker { id=2; toString(){return 'B'} }
export function unrelated(x: Other) { return x.toString() }
export function ordinary(x: object) { return x.toString() }`
	const client = `import { A,C,Parent,Child,Both } from './model';
export function specific(x:A) { return x.toString() }
export function inherited(x:C) { return x.toString() }
export function base(x:Parent) { return x.toString() }
export function sub(x:Child) { return x.toString() }
export function either(x:A | import('./other').Other) { return x.toString() }
export function both(x:Both) { return x.toString() }`
	for _, size := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			for i := range size {
				write(fmt.Sprintf("noise%d.ts", i), "export {}")
			}
			library := write("model.ts", model)
			caller := write("call.ts", client)
			write("other.ts", decoy)
			s := tsSession(t, root)
			s.ctx = t.Context()
			type site struct {
				uri  string
				line uint32
			}
			for _, tc := range []struct {
				line, own uint32
				related   []site
			}{
				{1, 1, []site{{library, 2}, {caller, 1}, {caller, 2}, {caller, 5}}},
				{2, 2, []site{{library, 1}, {caller, 1}, {caller, 2}, {caller, 5}}},
				{3, 4, []site{{library, 3}, {library, 5}, {library, 6}, {caller, 3}, {caller, 4}, {caller, 6}}},
				{4, 5, []site{{library, 3}, {library, 4}, {library, 6}, {caller, 3}, {caller, 4}, {caller, 6}}},
				{6, 6, []site{{library, 3}, {library, 4}, {library, 5}, {caller, 3}, {caller, 4}, {caller, 6}}},
			} {
				pos := protocol.Position{Line: tc.line, Character: uint32(strings.Index(strings.Split(client, "\n")[tc.line], "toString"))}
				p := params{Document: document{URI: caller}, Position: pos}
				for _, include := range []bool{false, true} {
					p.Context.IncludeDeclaration = include
					want := map[site]bool{}
					for _, hit := range tc.related {
						want[hit] = true
					}
					if include {
						want[site{library, tc.own}] = true
					}
					answer, err := s.query(request{Method: "textDocument/references"}, p)
					if err != nil {
						t.Fatal(err)
					}
					for _, loc := range answer.([]protocol.Location) {
						hit := site{loc.URI, loc.Range.Start.Line}
						if !want[hit] {
							t.Fatalf("caller line %d include=%v unexpected %v", tc.line, include, loc)
						}
						delete(want, hit)
					}
					if len(want) > 0 {
						t.Fatalf("caller line %d include=%v missing %v", tc.line, include, want)
					}
				}
			}
		})
	}
}

func TestTypeScriptImplicitObjectRename(t *testing.T) {
	// A workspace can supply its own Object. The ordinary out-of-root
	// library protection cannot catch an edit to that declaration.
	const lib = `interface Object { toString(): string }
interface Array<T> { length:number }
interface Boolean {} interface Function {} interface IArguments {}
interface CallableFunction {} interface NewableFunction {}
interface Number {} interface RegExp {} interface String {}`
	const caller = `import { A,C } from './model';
export function use(x:A) { return x.toString() }
new C().toString();`
	const noise = `import { Marker } from './model';
export class B implements Marker { id=2; toString(){return 'B'} }
export function unrelated(x:B) { return x.toString() }
export function ordinary(x:object) { return x.toString() }`
	for _, tc := range []struct {
		name, base, extra string
		safe              bool
	}{
		{name: "marker", base: "implements Marker"},
		{name: "union", extra: "\nexport function mixed(x:A | import('./noise').B) { return x.toString() }"},
		{name: "ordinary", safe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			write("tsconfig.json", `{"compilerOptions":{"noLib":true,"target":"ES2022","module":"ESNext","moduleResolution":"bundler"}}`)
			write("lib.d.ts", lib)
			model := "export interface Marker { id:number }\nexport class A " + tc.base + " { id=1; toString(){return 'A'} }\nexport class C extends A { override toString(){return 'C'} }"
			library := write("model.ts", model)
			app := write("call.ts", caller+tc.extra)
			write("noise.ts", noise)
			s := tsSession(t, root)
			s.ctx = t.Context()
			for _, query := range []struct {
				uri, text string
				line      uint32
			}{{library, model, 1}, {app, caller, 1}, {app, caller, 2}} {
				line := strings.Split(query.text, "\n")[query.line]
				p := params{Document: document{URI: query.uri}, Position: protocol.Position{Line: query.line, Character: uint32(strings.Index(line, "toString"))}}
				prepared, failure := s.query(request{Method: "textDocument/prepareRename"}, p)
				if failure != nil {
					t.Fatal(failure)
				}
				p.NewName = "describe"
				result, failure := s.query(request{Method: "textDocument/rename"}, p)
				if !tc.safe {
					if prepared != nil || failure == nil || result != nil {
						t.Fatalf("unsafe rename from %v: prepared %v result %v error %v", query, prepared, result, failure)
					}
					continue
				}
				if failure != nil || prepared == nil || prepared.(obj)["placeholder"] != "toString" {
					t.Fatal(prepared, failure)
				}
				got := result.(obj)["changes"].(map[string][]protocol.TextEdit)
				if len(got) != 2 || len(got[app]) != 2 || len(got[library]) != 2 {
					t.Fatalf("expected only A, C and their calls: %v", got)
				}
			}
		})
	}
}
