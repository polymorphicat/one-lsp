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

func TestCommonJSObjectClassType(t *testing.T) {
	const main = "/project/main.js"
	const source = "const {Base: Brush} = require('./api.js')\n/** @param {Brush} item */\nfunction draw(item) {return item.run()}"
	const model = "class Base { run() {return 1} }\nmodule.exports = {Base}"
	files := map[string]string{main: source, "/project/api.js": model}
	read := func(file string) (string, bool) {
		text, ok := files[file]
		return text, ok
	}
	input := NewFileSet(files)
	issues, reason := Check(t.Context(), main, "", true, input, read)
	if len(issues) > 0 || reason != "" {
		t.Fatalf("unexpected JSDoc diagnostics %v (%s)", issues, reason)
	}
	offset := strings.LastIndex(source, "run()")
	q := MemberQuery{Method: "textDocument/definition", JavaScript: true, Offset: offset, At: Position{Line: 2, Character: uint32(strings.Index("function draw(item) {return item.run()", "run()"))}}
	result, ok := Members(t.Context(), []string{main}, "", input, read, q)
	if !ok || len(result.Sites) != 1 || result.Sites[0].Path != "/project/api.js" || result.Sites[0].Range.Start != (Position{Character: uint32(strings.Index(model, "run()"))}) {
		t.Fatalf("missing CommonJS class method %v", result.Sites)
	}
}
