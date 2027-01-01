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
