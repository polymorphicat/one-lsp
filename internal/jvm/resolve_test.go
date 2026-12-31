package jvm

import (
	"slices"
	"testing"
)

func TestExtensionReceivers(t *testing.T) {
	const ext = `package extensions
class A
class B
fun A.describe() = "A"
fun B.describe() = "B"
`
	const kt = `package other
import extensions.*
fun describeA(a: A) = a.describe()
`
	const java = `package other;
import extensions.UserKt;
import extensions.B;
class Client { String call(B b) {return UserKt.describe(b);} }
`
	const other = "file:///Other.kt"
	idx := workspace(t, map[string]string{userURI: ext, serviceURI: java, other: kt})
	for _, tt := range []struct{ uri, src, from, to string }{
		{other, kt, "a.|describe", "A.|describe"},
		{serviceURI, java, "UserKt.|describe", "B.|describe"},
	} {
		got := idx.Definition(tt.uri, pos(t, tt.src, tt.from))
		if len(got) != 1 || got[0].URI != userURI || got[0].Range.Start != pos(t, ext, tt.to) {
			t.Errorf("extension %s: %+v", tt.from, got)
		}
	}
	items := idx.Complete(other, kt, pos(t, kt, "a.|describe"))
	if !slices.ContainsFunc(items, func(item Completion) bool { return item.Label == "describe" }) {
		t.Fatalf("missing extension completion %v", items)
	}
}

func TestNoImplicitFallback(t *testing.T) {
	for _, tt := range []struct{ uri, src string }{
		{userURI, "class Foo {\n fun greet() = 42\n fun f(bars: List<Bar>) = bars[0].greet()\n}\n"},
		{serviceURI, "class Foo { int greet(){return 42;} int f(Bar[] bars){return bars[0].greet();} }"},
	} {
		idx := workspace(t, map[string]string{tt.uri: tt.src})
		if refs := idx.References(tt.uri, pos(t, tt.src, " |greet()"), false); len(refs) != 0 {
			t.Errorf("wrong enclosing class references: %v", refs)
		}
	}
}

func TestFilePrivateAndOverloads(t *testing.T) {
	const a = `package demo
private fun parse(n: Int) = n
private fun parse(n: String) = n.length
fun test() = parse("text")
`
	const b = `package demo
private fun parse(n: String) = 0
fun testB() = parse("text")
`
	idx := workspace(t, map[string]string{userURI: a, "file:///Other.kt": b})
	d := idx.Definition(userURI, pos(t, a, `= |parse("text")`))
	if len(d) != 1 || d[0].URI != userURI || d[0].Range.Start != pos(t, a, "fun |parse(n: String)") {
		t.Errorf("overload: %v", d)
	}
	if refs := idx.References(userURI, pos(t, a, "fun |parse(n: String)"), false); len(refs) != 1 || refs[0].URI != userURI {
		t.Errorf("private references: %v", refs)
	}
}
