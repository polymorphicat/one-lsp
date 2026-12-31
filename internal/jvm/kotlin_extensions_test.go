package jvm

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestRenameKotlinExtensions(t *testing.T) {
	checkRename(t, "label", map[string]string{
		"Names.kt": "package demo\nclass Card\nfun Card.|label() = 1\n",
		"Other.kt": "package demo\nclass Team\nfun Team.label() = 2\n",
		"Use.kt":   "package demo\nfun render(c: Card?, t: Team) { c?.|label(); t.label(); c!!.|label() }\n",
		"Main.kt":  "package client\nimport demo.*\nfun render(card: Card, team: Team) { card.|label(); team.label() }",
		"Use.java": "package demo; class Use { int value(Card c) { return NamesKt.|label(c); } }",
	})
	checkRename(t, "label", map[string]string{
		"Names.kt":         "package demo\nclass Card\nfun Card?.|label() = 1\n",
		"Other.kt":         "package a\nimport demo.Card\nimport demo.|label as shown\nfun show(c: Card?) = c.shown()",
		"build.gradle.kts": "import demo.Card\nimport demo.|label\nval size = Card().|label()\n",
	})
}

func TestKotlinExtensionFacadeOverloads(t *testing.T) {
	const api = "package demo\nclass Card\nclass Team\nfun Card.|label() = 1\nfun Team.label() = 2\n"
	const use = "package demo; class Use { int run(Card c, Team t) { return NamesKt.|label(c) + NamesKt.label(t); } }"
	checkRename(t, "label", map[string]string{"Names.kt": api, "Use.java": use})
	const target = "file:///src/Names.kt"
	idx := workspace(t, map[string]string{
		target:                 strings.ReplaceAll(api, "|", ""),
		"file:///src/Use.java": strings.Replace(use, "|label(c)", "label(unknown)", 1),
	})
	if _, _, edits, err := idx.RenameSites(t.Context(), target, pos(t, strings.ReplaceAll(api, "|", ""), "Card.|label("), "display"); err == nil || len(edits) != 0 {
		t.Fatalf("ambiguous facade call %+v", edits)
	}
}

func TestRenameKotlinExtensionSafety(t *testing.T) {
	for _, tc := range []struct{ name, decl, use string }{
		{"unknown receiver", "class A", "fun use() = unknown.label()"},
		{"member collision", "class A { fun display() = 2 }", ""},
		{"overloaded receiver", "class A\nfun A.label(n: Int) = n", "fun use(a: A) = a.label()"},
		{"shared import", "class A\nclass B\nfun B.label() = 2", "package client\nimport demo.label\nfun use(b: demo.B) = b.label()"},
		{"derived receiver", "open class A\nclass B : A()\nfun B.label() = 2", "fun use(b: B) = b.label()"},
		{"unknown type", "", "fun use(x: A) = x.label()"},
		{"unknown type alias", "typealias A = String", ""},
		{"shadowed", "class A { fun label() = 2 }", "fun use(a:A) = a.label()"},
		{"missing expression", "class A", "fun use(a: List<A>) = a[0].label()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const uri = "file:///src/Names.kt"
			body := "package demo\n" + tc.decl + "\nfun A.label() = 1\n"
			use := tc.use
			if !strings.HasPrefix(use, "package ") {
				use = "package demo\n" + use + "\n"
			}
			idx := workspace(t, map[string]string{uri: body, "file:///src/Use.kt": use})
			if _, _, edits, err := idx.RenameSites(t.Context(), uri, pos(t, body, "fun A.|label()"), "display"); err == nil || len(edits) != 0 {
				t.Fatalf("unsafe rename accepted %+v", edits)
			}
		})
	}
}

func TestNullableGuards(t *testing.T) {
	const uri = "file:///src/Api.kt"
	const src = `class Card(val name: String)
fun Card.show() = name
fun nullVal() { val c: Card? = null; c.show() }
fun nonNullVal() { val c: Card? = Card("ok"); c.show() }
fun assertion(c: Card?) { c!!.show(); c.show() }
fun plain(s: String?) = s.length
fun conditional(c: Card?) { val kept = c ?: Card("default"); c.show() }
fun exits(c: Card?) { val kept = c ?: return; c.show() }
fun both(c: Card?) = c == null || c.name.isEmpty()
fun shadow(c: Card?) { if (c != null) c.show(); c.show() }
fun exception(c: Card?) { if (c == null) { throw Error() }; c.show() }
`
	idx := workspace(t, map[string]string{uri: src})
	got := idx.TypeProblems(t.Context(), uri, []byte(src))
	if idx.Partial(uri) || len(got) != 4 {
		t.Fatalf("unexpected diagnostics %+v %v", got, idx.Problems(uri))
	}
	for i, mark := range []string{"= null; c|.show", "= s|.length", `default"); c|.show`, "c.show(); c|.show"} {
		if got[i].Code != "UNSAFE_CALL" || got[i].Range.Start != pos(t, src, mark) {
			t.Fatalf("unexpected report %+v for %q", got[i], mark)
		}
	}
}

func TestNullableReceiverDiagnostics(t *testing.T) {
	const api = "file:///src/Api.kt"
	const use = "file:///src/Use.kts"
	const decls = `package demo
class User(val name: String)
fun User.show() = name
fun User?.optional() = this?.name
fun String.special() = length
`
	const calls = `package demo
fun unsafe(x: User?) { println("🐱"); x.show() }
fun field(x: User?) = x.name
fun checked(x: User?) = if (x != null) x.show() else ""
fun inverted(x: User?) = if (null == x) "" else x.show()
fun guard(x: User?) { if (x == null) return; x.show() }
fun chained(x: User?) = x != null && x.name.isNotEmpty()
fun guard2(x: User?) { x ?: return; x.show() }
fun require(x: User?) { requireNotNull(x); x.show() }
fun nullable(x: User?) { x.optional(); x.toString(); x.hashCode(); x?.show(); x!!.show() }
fun notNull(x: User) = x.show()
fun plain(x: String?) = x.special()
fun unknown(x: User?) = x.unknown()
`
	check := func(idx *Index) {
		t.Helper()
		if idx.Partial(use) || idx.Partial(api) {
			t.Fatalf("parse errors %v %v", idx.Problems(use), idx.Problems(api))
		}
		problems := idx.TypeProblems(t.Context(), use, []byte(calls))
		want := []string{"🐱\"); x|.show", "field(x: User?) = x|.name", "plain(x: String?) = x|.special"}
		if len(problems) != len(want) {
			t.Fatalf("unexpected nullable calls %+v", problems)
		}
		for i, d := range problems {
			start := pos(t, calls, want[i])
			end := start
			end.Character++
			if d.Code != "UNSAFE_CALL" || d.Severity != 1 || d.Range != (Range{Start: start, End: end}) {
				t.Errorf("unexpected diagnostic %+v wanted %v", d, start)
			}
		}
	}
	files := map[string]string{api: decls, use: calls}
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
			t.Fatal("cache restore failed")
		}
	}
	check(restored)
	if err := idx.Update(api, []byte(strings.Replace(decls, "fun User.show", "fun User?.show", 1))); err != nil {
		t.Fatal(err)
	}
	if got := idx.TypeProblems(t.Context(), use, []byte(calls)); len(got) != 2 {
		t.Fatalf("stale diagnostics %+v", got)
	}
	check(restored)
}
