package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestTypeScriptTypedSignatureFastPath(t *testing.T) {
	root := t.TempDir()
	const lib = `export function clamp(value: number, min: number, max: number): number { return value; }
export function pick<T>(x: T): T { return x; }
export function flag(x: boolean): boolean;
export function flag(x: string): string;
export function flag(x: any): any { return x; }
export function inferred(x: string) { return x.length; }
export function method(this: {name: string}, x: number): string { return this.name; }`
	const caller = `import { clamp, clamp as bound, pick, flag, inferred, method } from "./lib";
const n = clamp(1, 2, 3);
const b = bound(1, 2, 3);
const p = pick("test");
const f = flag("test");
const l = inferred("test");
method(1);`
	for name, text := range map[string]string{"lib.ts": lib, "caller.ts": caller} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root)
	uri := fileURI(filepath.Join(root, "caller.ts"))
	s.reload(uri)
	s.reload(fileURI(filepath.Join(root, "lib.ts")))
	position := syntax.Positions([]byte(caller))
	for _, name := range []string{"clamp", "bound", "pick", "flag", "inferred", "method"} {
		p := position(strings.Index(caller, name+"("))
		if got := s.sourceSignature(uri, p); (got != nil) != (name == "clamp") {
			t.Errorf("%s: unexpected fast signature %v", name, got)
		}
	}
	query := params{Document: document{URI: uri}, Position: position(strings.Index(caller, "2, 3"))}
	result, failure := s.query(request{Method: "textDocument/signatureHelp"}, query)
	if failure != nil || result == nil {
		t.Fatalf("typed signature: %v %v", result, failure)
	}
	if reply, ok := result.(map[string]any); !ok || reply["activeParameter"] != 1 {
		t.Fatalf("simple signature built a compiler service or selected a wrong parameter: %v", result)
	}
}
