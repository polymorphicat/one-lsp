package jvm

import (
	"strings"
	"testing"
)

func TestKotlinNullableValues(t *testing.T) {
	const api = `package demo
fun consume(text: String) {}
fun optional(text: String?) {}
fun overloaded(value: Int) {}
fun overloaded(value: String?) {}
fun <T> generic(item: T) {}
`
	const java = `package demo;
public class Legacy { public static void accept(String text) {} }
`
	const good = `package demo
fun pass(text: String?): String? {
    val copy: String? = text
    var slot: String? = null
    slot = text
    optional(text)
    overloaded(text)
    generic<String?>(text)
    Legacy.accept(text)
    consume(text ?: "")
    text?.let { consume(it) }
    if (text != null) consume(text)
    if (text?.length != null) consume(text)
    if (text == null) return null
    consume(text)
    return text
}
fun checked(text: String?): String { requireNotNull(text) { "missing" }; return text }
fun verified(text: String?) { check(text != null) { "missing" }; consume(text) }
fun nonblank(text: String?) { if (!text.isNullOrBlank()) consume(text) }
fun nonempty(text: String?) { if (text.isNullOrEmpty()) return; consume(text) }
fun alternate(text: String?) { if (text != null) println(text) else return; consume(text) }
fun defaulted(text: String?): String { val copy = text ?: return ""; return text }
fun force(text: String?): String = text!!
fun reject(text: String?) { text ?: error("missing"); consume(text) }
fun forwarded(text: String?) { println(text ?: return); consume(text) }
fun asserted(text: String?) { println(text!!); consume(text) }
fun cast(text: String?) { text as String; consume(text) }
fun alias(text: String?) { val other = text; if (other != null) consume(text) }
fun named(text: String?) { kotlin.requireNotNull(value = text) { "name" }; consume(text) }
fun commented(text: String?) { if (text == null) { return /* empty */ }; consume(text) }
fun nested(text: String?) {
    if (text == null) return
    fun local(): String = text
    consume(local())
}
fun condition(flag: Boolean?) { if (flag != null && flag) println(flag) }
`
	const bad = `package demo
fun echo(text: String?): String = text
fun ignored(text: String?) { println(text ?: "absent"); consume(text) }
fun noProof(text: String?) { text as? String; consume(text) }
fun different(text: String?, other: String?) { requireNotNull(other) { "missing" }; consume(text) }
fun broken(text: String?, flag: Boolean?): String {
    val copy: String = (text)
    consume(text = text)
    generic<String>(text)
    val missing: String? = null
    consume(missing)
    if (flag) println("👋")
    if (text.isNullOrBlank()) consume(text)
    if (text != null) return "present"
    return text
}
`
	want := []struct{ code, marker, found string }{
		{"jvm.return", "String = |text", "String?"},
		{"jvm.argument", `"absent"); consume(|text`, "String?"},
		{"jvm.argument", "as? String; consume(|text", "String?"},
		{"jvm.argument", `"missing" }; consume(|text`, "String?"},
		{"jvm.assignment", "copy: String = |(text)", "String?"},
		{"jvm.argument", "text = |text", "String?"},
		{"jvm.argument", "generic<String>(|text", "String?"},
		{"jvm.argument", "consume(|missing)", "String?"},
		{"jvm.condition", "if (|flag)", "Boolean?"},
		{"jvm.argument", "isNullOrBlank()) consume(|text", "String?"},
		{"jvm.return", "return |text", "String?"},
	}
	for _, ext := range []string{".kt", ".kts"} {
		t.Run(ext, func(t *testing.T) {
			const apiURI = "file:///src/Api.kt"
			const javaURI = "file:///src/Legacy.java"
			uri := "file:///src/Quality" + ext
			idx := workspace(t, map[string]string{apiURI: api, javaURI: java})
			if idx.Partial(apiURI) || idx.Partial(javaURI) {
				t.Fatal("partial API parse")
			}
			for _, src := range []string{good, bad, good} {
				if err := idx.Update(uri, []byte(src)); err != nil || idx.Partial(uri) {
					t.Fatalf("could not parse %s: %v", uri, err)
				}
				got := idx.TypeProblems(t.Context(), uri, []byte(src))
				if src == good {
					if len(got) != 0 {
						t.Errorf("unexpected diagnostics on valid Kotlin: %+v", got)
					}
					continue
				}
				if len(got) != len(want) {
					t.Fatalf("wanted %d diagnostics, got %+v", len(want), got)
				}
				for i, w := range want {
					if got[i].Code != w.code || got[i].Range.Start != pos(t, bad, w.marker) || !strings.Contains(got[i].Message, w.found) {
						t.Errorf("%s: got %+v", w.marker, got[i])
					}
				}
			}
		})
	}
}
