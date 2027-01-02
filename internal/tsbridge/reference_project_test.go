package tsbridge

import (
	"context"
	"strings"
	"testing"
)

func TestReferenceProjectUsesConfiguredRootsAndImmutableInputs(t *testing.T) {
	const config = "/root/tsconfig.json"
	const decl = "/root/store.ts"
	const use = "/root/use.ts"
	const model = "export class Store { visit() {} }"
	const caller = "import {Store} from './store'; new Store().visit()"
	texts := map[string]string{
		config:                     `{"extends":"./tsconfig.base.json","include":["*.ts"],"exclude":["hidden.ts"]}`,
		"/root/tsconfig.base.json": `{"compilerOptions":{"strict":true}}`,
		decl:                       model, use: caller, "/root/hidden.ts": caller,
		"/root/unrelated.ts": "class Other { visit(){} }; new Other().visit()",
	}
	p := NewReferenceProject(t.Context(), config, texts)
	if p == nil {
		t.Fatal("no reference program")
	}
	at := func(text string, include bool) MemberQuery {
		n := strings.Index(text, "visit")
		return MemberQuery{Method: "textDocument/references", At: Position{Character: uint32(n)}, Offset: n, IncludeDeclaration: include}
	}
	for _, include := range []bool{true, false, true} {
		r, ok := p.Navigation(t.Context(), decl, at(model, include))
		if !ok || r.ReferenceTarget.Path != decl {
			t.Fatalf("missing target: %+v", r)
		}
		count := 0
		for _, site := range r.Sites {
			switch site.Path {
			case decl:
				if !include {
					t.Fatal("declaration leaked into callers")
				}
			case use:
				count++
			default:
				t.Fatalf("unexpected site %+v", site)
			}
		}
		if count != 1 || len(r.Sites) > 2 || include && len(r.Sites) != 2 {
			t.Fatalf("sites %+v", r.Sites)
		}
	}
	q := at(caller, false)
	q.Method = "textDocument/definition"
	if r, ok := p.Navigation(t.Context(), use, q); !ok || len(r.Sites) != 1 || r.Sites[0].Path != decl {
		t.Fatalf("definition %+v", r)
	}
	q.Method = "textDocument/rename"
	if _, ok := p.Navigation(t.Context(), use, q); ok {
		t.Fatal("read-only graph authorized rename")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := p.Navigation(ctx, use, at(caller, false)); ok || p.program != nil {
		t.Fatal("cancelled lookup retained program")
	}
	if NewReferenceProject(ctx, config, texts) != nil {
		t.Fatal("built cancelled project")
	}
}

func TestReferenceProjectRejectsPartialConfigs(t *testing.T) {
	const cfg = "/root/tsconfig.json"
	for _, data := range []string{`{"extends":"./missing.json"}`, `{"files":[]}`, `{"compilerOptions":`} {
		if NewReferenceProject(t.Context(), cfg, map[string]string{cfg: data, "/root/a.ts": "export {}"}) != nil {
			t.Fatalf("accepted %s", data)
		}
	}
}

func TestReferenceProjectReplacement(t *testing.T) {
	const model = "/src/model.ts"
	const use = "/src/main.ts"
	const config = "/src/tsconfig.json"
	const src = "export class Cat { run(){} }; export class Seal { run(){} }"
	const caller = "import {Cat,Seal} from './model'; new Cat().run()"
	p := NewReferenceProject(t.Context(), config, map[string]string{model: src, use: caller, config: "{}"})
	if !p.Usable() {
		t.Fatal("no project")
	}
	old := p.program.GetSourceFile(model)
	query := MemberQuery{Method: "textDocument/definition"}
	check := func(text string, want int) {
		t.Helper()
		query.Offset = strings.Index(text, "run")
		query.At.Character = uint32(query.Offset)
		r, ok := p.Navigation(t.Context(), use, query)
		if !ok || len(r.Sites) != 1 || r.Sites[0].Path != model || int(r.Sites[0].Range.Start.Character) != want {
			t.Fatalf("stale or missing definition: %+v", r)
		}
	}
	check(caller, strings.Index(src, "run"))
	next := strings.Replace(caller, "new Cat", "new Seal", 1)
	if !p.Update(t.Context(), use, next) || p.program.GetSourceFile(model) != old || p.Matches(use, caller) || !p.Matches(use, next) {
		t.Fatal("failed single-file refresh")
	}
	check(next, strings.LastIndex(src, "run"))
	if p.Update(t.Context(), use, strings.Replace(next, "./model", "./other", 1)) {
		t.Fatal("retained stale resolution after import changed")
	}
}
