package tsbridge

import "testing"

func TestFormatDistinguishesClosureDocumentationAndBrokenJS(t *testing.T) {
	const comment = "/**\n * @template T, K\n * @typedef {function(T): K} Key\n */\n"
	const name = "/helpers.js"
	if _, ok := Format(name, comment+"const a = ; use( b,1 )", 2, false); ok {
		t.Fatal("should reject malformed JS even alongside documentation issues")
	}
	text := comment + "const value=use( a,1 );\n"
	result, ok := Format(name, text, 2, false)
	if !ok {
		t.Fatal("unexpected refusal to format JavaScript with Closure-style JSDoc")
	}
	for i := len(result) - 1; i >= 0; i-- {
		e := result[i]
		if e.Start < len(comment) || text[e.Start:e.End] == e.Text {
			t.Fatalf("unnecessary edit %+v", e)
		}
		text = text[:e.Start] + e.Text + text[e.End:]
	}
	if text != comment+"const value = use(a, 1);\n" {
		t.Fatalf("unexpected result %q", text)
	}
	if edits, ok := Format(name, text, 2, false); !ok || len(edits) > 0 {
		t.Fatalf("second pass: %+v", edits)
	}
}
