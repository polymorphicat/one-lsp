package tsbridge

import (
	"testing"

	"github.com/microsoft/typescript-go/internal/core"
)

func TestReferenceProjectBindingSource(t *testing.T) {
	const config, path = "/project/tsconfig.json", "/project/name.ts"
	const text = "export const value = 1"
	texts := map[string]string{config: `{"compilerOptions":{"moduleDetection":"legacy"},"include":["*.ts","*.tsx"],"exclude":["hidden.ts"]}`, path: text,
		"/project/view.tsx": "export const view = <b/>", "/project/hidden.ts": text,
		"/project/api.d.ts": "export declare const value: number"}
	p := NewReferenceProject(t.Context(), config, nil, texts)
	if p == nil {
		t.Fatal("no project")
	}
	for _, name := range []string{path, "/project/view.tsx"} {
		file := p.bindingSource(name, []byte(texts[name]), core.GetScriptKindFromFileName(name))
		if file == nil || file != p.program.GetSourceFile(name) {
			t.Errorf("did not reuse %s", name)
		}
	}
	for _, name := range []string{"/project/hidden.ts", "/project/api.d.ts", "/other/name.ts"} {
		if p.bindingSource(name, []byte(texts[name]), core.ScriptKindTS) != nil {
			t.Errorf("unexpected source for %s", name)
		}
	}
	if p.bindingSource(path, []byte(text+" "), core.ScriptKindTS) != nil ||
		p.bindingSource(path, []byte(text), core.ScriptKindJS) != nil ||
		p.bindingSource(path, []byte(text), core.ScriptKindTSX) != nil {
		t.Fatal("incorrect source or kind")
	}
	if !p.Update(t.Context(), path, text+";") {
		t.Fatal("update refused")
	}
	if p.bindingSource(path, []byte(text), core.ScriptKindTS) != nil ||
		p.bindingSource(path, []byte(text+";"), core.ScriptKindTS) == nil {
		t.Fatal("retained stale bindings after update")
	}
	p.program = nil
	if p.bindingSource(path, []byte(text+";"), core.ScriptKindTS) != nil {
		t.Fatal("detached program")
	}
}

func TestBindingSourceRequiresStandaloneModuleOptions(t *testing.T) {
	const config = "/project/tsconfig.json"
	for _, tc := range []struct{ name, opts, src string }{
		{"script.ts", `{"moduleDetection":"force"}`, "const a=1,g=2; const x = await /a/g;"},
		{"page.tsx", `{"jsx":"react-jsx","moduleDetection":"auto"}`, "const a=1,g=2; const x = await /a/g; const b = <div/>"},
	} {
		path := "/project/" + tc.name
		files := map[string]string{config: `{"compilerOptions":` + tc.opts + `}`, path: tc.src}
		p := NewReferenceProject(t.Context(), config, nil, files)
		if !p.HasSource(path) {
			t.Fatal("missing fixture input", path)
		}
		if p.bindingSource(path, []byte(tc.src), core.GetScriptKindFromFileName(path)) != nil {
			t.Error("shared a configuration-dependent parse", path)
		}
	}
}
