package tsbridge

import (
	"strings"
	"testing"
)

func TestClosureCallbackPreservesOffsetsAndCode(t *testing.T) {
	const prefix = "const label='😀 function(T): T';\n"
	const body = "/**\n * @template T\n * @typedef {function(T): string} Label\n */\n/** @typedef {function(): number} Value */\n"
	const suffix = "exports.label = (arg) => String(arg);\n"
	src := prefix + body + suffix
	file := withClosureCallbacks(parseBuffer("/lib.js", src))
	if len(file.Diagnostics()) != 0 || file.Text() == src || len(file.Text()) != len(src) ||
		!strings.HasPrefix(file.Text(), prefix) || !strings.HasSuffix(file.Text(), suffix) {
		t.Fatal(file.Text(), file.Diagnostics())
	}
	for _, word := range []string{"T)", "string}", "number}", "Value", "exports.label"} {
		if strings.LastIndex(src, word) != strings.LastIndex(file.Text(), word) {
			t.Fatalf("%q moved", word)
		}
	}
	for _, raw := range []string{"function(T): R", "const a = 'function(X): string'", "// function(T): R\nconst x = ;", "/** @typedef {function(number,string): number} Other */"} {
		if got := withClosureCallbacks(parseBuffer("/lib.js", raw)).Text(); got != raw {
			t.Fatalf("unexpected rewrite: %s", got)
		}
	}
}
