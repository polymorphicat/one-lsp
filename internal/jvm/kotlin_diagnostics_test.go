package jvm

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

const kotlinGenericAPI = `package api
fun <T> echo(value: T): T = value
fun <K, V> choose(key: K, left: V, right: V): V = left
fun <T> maybe(value: T?): T? = value
fun <T> accept(value: T) {}
fun <T> other(): T = error("unreachable")
`

func TestKotlinGenericDiagnostics(t *testing.T) {
	const api = "file:///src/Api.kt"
	const valid = "file:///src/Valid.kt"
	const invalid = "file:///src/Invalid.kt"
	const good = `package demo
import api.*
fun ok() {
    val wide: Long = echo(1)
    val small: Byte = choose(1, 2, 3)
    val ok: String = echo<String>("hi")
    val both: Any = choose("a", true, "str")
    val nullable: String? = echo<String?>(null)
    val optional: String? = maybe<String>(null)
    val named: Boolean = choose(right = false, key = "id", left = true)
    val specified: Long = choose<String, Long>("id", 1, 2)
    val a: Any = echo<Any>(1)
    val implicit: Int = other()
}
`
	const bad = `package demo
import api.*
fun number(value: Int) {}
fun bad(): Int {
    val a: String = echo<Int>(1)
    val b: String = choose("a", true, false)
    val c: Boolean = choose(right = "bad", key = true, left = "first")
    val d: String = other<Boolean>()
    number(choose(0, "bad", "second"))
    accept<String>(42)
    echo<Int>(null)
    choose<String, Boolean>(right = 42, left = false, key = "id")
    return echo<String>("bad")
}
`
	want := []struct{ code, marker string }{
		{"jvm.assignment", "a: String = |echo"},
		{"jvm.assignment", "b: String = |choose"},
		{"jvm.assignment", "c: Boolean = |choose"},
		{"jvm.assignment", "d: String = |other"},
		{"jvm.argument", "number(|choose"},
		{"jvm.argument", "accept<String>(|42"},
		{"jvm.argument", "echo<Int>(|null"},
		{"jvm.argument", "right = |42"},
		{"jvm.return", "return |echo"},
	}
	check := func(idx *Index) {
		t.Helper()
		if idx.Partial(api) || idx.Partial(valid) || idx.Partial(invalid) {
			t.Fatal("partial parse")
		}
		if got := idx.TypeProblems(t.Context(), valid, []byte(good)); len(got) != 0 {
			t.Errorf("valid Kotlin reported %+v", got)
		}
		got := idx.TypeProblems(t.Context(), invalid, []byte(bad))
		if len(got) != len(want) {
			t.Fatalf("wanted %d mismatches, got %+v", len(want), got)
		}
		for i, w := range want {
			if got[i].Code != w.code || got[i].Range.Start != pos(t, bad, w.marker) {
				t.Errorf("%s got %+v", w.marker, got[i])
			}
		}
	}
	files := map[string]string{api: kotlinGenericAPI, valid: good, invalid: bad}
	idx := workspace(t, files)
	check(idx)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	restored := New()
	for uri := range files {
		key := indexcache.For(uri, [32]byte{})
		idx.Save(uri, cache, key)
		cache.Flush()
		if !restored.Restore(uri, cache, key) {
			t.Fatalf("failed to restore %s", uri)
		}
	}
	check(restored)
	if err := idx.Update(api, []byte(strings.Replace(kotlinGenericAPI, "fun <T> other(): T", "fun <T> other(): String", 1))); err != nil {
		t.Fatal(err)
	}
	if got := idx.TypeProblems(t.Context(), invalid, []byte(bad)); len(got) != len(want)-1 {
		t.Fatalf("stale generic result %+v", got)
	}
	check(restored)
}

func TestKotlinSmartCastAfterSafeCalls(t *testing.T) {
	const goodURI = "file:///src/Safe.kt"
	const badURI = "file:///src/Unsafe.kt"
	const good = `package demo
fun equal(x: String?) = if (x?.length == 2) x.length else 0
fun reversed(x: String?) = if (true == x?.startsWith("a")) x.length else 0
fun exited(x: String?) { val size = x?.length ?: return; println(x.length) }
fun inverted(x: String?) { if (x?.length != 2) return; println(x.length) }
fun spaced(x: String?) { if (x ?. length != null) println(x.length) }
fun chained(x: String?) = x?.trim()?.length != null && x.length > 0
fun flagged(x: String?) = if (x?.isNotEmpty() == false) x.length else 0
`
	const bad = `package demo
fun unequal(x: String?) = if (x?.length != 2) x.length else 0
fun nullableType(x: String?) = if (x is String?) x.length else 0
fun fallback(x: String?) { val size = x?.length ?: 0; println(x.length) }
fun negative(x: String?) = x?.isNotEmpty() != true && x.length > 0
fun mixed(x: String?) = if ((x?.length ?: 0) == 0) x.length else 0
fun other(x: String?, y: Int?) = if (x?.length == y) x.length else 0
`
	idx := workspace(t, map[string]string{goodURI: good, badURI: bad})
	if idx.Partial(goodURI) || idx.Partial(badURI) {
		t.Fatal("partial parse")
	}
	if got := idx.TypeProblems(t.Context(), goodURI, []byte(good)); len(got) != 0 {
		t.Errorf("spurious unsafe calls %+v", got)
	}
	items := idx.TypeProblems(t.Context(), badURI, []byte(bad))
	want := []string{"!= 2) x|.length", "is String?) x|.length", "println(x|.length", "true && x|.length", "== 0) x|.length", "== y) x|.length"}
	if len(items) != len(want) {
		t.Fatalf("wanted %d unsafe calls, got %+v", len(want), items)
	}
	for i, mark := range want {
		if items[i].Code != "UNSAFE_CALL" || items[i].Range.Start != pos(t, bad, mark) {
			t.Errorf("%s got %+v", mark, items[i])
		}
	}
}

func TestKotlinGenericIntegerTargets(t *testing.T) {
	const uri = "file:///src/Numbers.kt"
	const good = `package demo
import api.*
fun <Int> shadow(value: Int): Int = echo<Int>(value)
fun <T> overloaded(value:T): T = value
fun overloaded(value:String): Boolean = true
fun good() {
    val direct: Long = echo((1))
    val outer: Long = (echo(1))
    val nullable: Int? = maybe<Int>(null)
    val exact: Boolean = overloaded("ok")
}
`
	const bad = `package demo
import api.*
fun wrong(input: Int) {
    val stored = echo(1)
    val a: Long = echo(input)
    val b: Long = echo<Int>(1)
    val c: Long = stored
}
`
	idx := workspace(t, map[string]string{"file:///src/Api.kt": kotlinGenericAPI, uri: good})
	if got := idx.TypeProblems(t.Context(), uri, []byte(good)); idx.Partial(uri) || len(got) != 0 {
		t.Fatalf("valid integer targets %+v", got)
	}
	if err := idx.Update(uri, []byte(bad)); err != nil {
		t.Fatal(err)
	}
	items := idx.TypeProblems(t.Context(), uri, []byte(bad))
	want := []string{"a: Long = |echo", "b: Long = |echo", "c: Long = |stored"}
	if len(items) != len(want) {
		t.Fatalf("fixed integer diagnostics %+v", items)
	}
	for i, mark := range want {
		if items[i].Code != "jvm.assignment" || items[i].Range.Start != pos(t, bad, mark) {
			t.Errorf("%s got %+v", mark, items[i])
		}
	}
}
