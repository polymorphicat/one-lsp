package lexical

import (
	"path/filepath"
	"reflect"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestECMAProjectBindings(t *testing.T) {
	root := t.TempDir()
	file := func(name string) string { return filepath.ToSlash(filepath.Join(root, name)) }
	inputs := map[string]string{
		file("tsconfig.json"): `{"compilerOptions":{"jsx":"preserve","moduleDetection":"legacy"},"include":["*.ts","*.tsx"]}`,
		file("use.tsx"):       "import { render as show } from './lib'; const face='😀'; export const node = <b>{show(face)}</b>",
		file("lib.ts"):        "export function render(data: string) { const val = data; return val }",
		file("bridge.ts"):     "export * from './lib'; export {render as run} from './lib'",
		file("scopes.ts"):     "export namespace A { export class Item { print(){} } } const x = new A.Item(); x.print()",
		file("recover.ts"):    "export function incomplete(x: ){return x}",
	}
	p := tsbridge.NewReferenceProject(t.Context(), file("tsconfig.json"), nil, inputs)
	if p == nil {
		t.Fatal("no project")
	}
	reused := ScriptIndex{Index: New(root), Project: p}
	fresh := New(root)
	compare := func(path, src string) {
		t.Helper()
		path = filepath.FromSlash(path)
		uri := protocol.FileURI(path)
		if err := reused.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if err := fresh.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(reused.DiskFile(uri), fresh.DiskFile(uri)) {
			t.Fatalf("unexpected binding differences in %s", path)
		}
	}
	for path, src := range inputs {
		if filepath.Ext(path) != ".json" {
			compare(path, src)
		}
	}
	compare(file("lib.ts"), "export function readNew(){}")
	compare(file("new.ts"), "export const fresh = 1")
}
