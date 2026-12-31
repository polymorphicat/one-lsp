package jvm

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestScalaExtractorScopesAndExtensions(t *testing.T) {
	const lib = "file:///domain/Domain.scala"
	const main = "file:///app/Display.scala"
	const api = `package domain
case class Pair[A, +B](first: B, second: A)
case class Dog(showDog: String)
case class Cat(showCat: String)
object Helpers {
  extension (x: Dog) def showAge(years: Int): Int = years
  extension (x: Cat) def showName: String = x.showCat
}
`
	const call = `package app
import domain.{Pair as Both, Cat, Dog}
import domain.Helpers.*
object Demo {
 def f(input: Both[Cat,Dog]) = input match {
    case Both(pet, _) if pet.showDog != "" => pet.showAge(1)
    case Both(_, pet) => pet.showName
 }
}
`
	files := map[string]string{lib: api, main: call}
	idx := workspace(t, files)
	check := func(t *testing.T, idx *Index) {
		t.Helper()
		for _, test := range []struct {
			call, binding, typ, ext, decl string
			items                         []string
		}{
			{"=> |pet.showAge", "Both(|pet,", "Dog", "pet.|showAge", "def |showAge", []string{"showAge", "showDog"}},
			{"=> |pet.showName", "Both(_, |pet)", "Cat", "pet.|showName", "def |showName", []string{"showCat", "showName"}},
		} {
			use := pos(t, call, test.call)
			at := pos(t, call, test.binding)
			if got := idx.Definition(main, use); len(got) != 1 || got[0].URI != main || got[0].Range.Start != at {
				t.Fatalf("binding %s: %v", test.call, got)
			}
			if h := idx.Hover(main, use); h == nil || !strings.Contains(h.Contents, "domain."+test.typ) {
				t.Fatalf("type of %s: %+v", test.call, h)
			}
			if defs := idx.TypeDefinition(main, use); len(defs) != 1 || defs[0].URI != lib || defs[0].Range.Start != pos(t, api, "class |"+test.typ) {
				t.Fatalf("type definition %s: %v", test.call, defs)
			}
			member := pos(t, call, test.ext)
			decl := pos(t, api, test.decl)
			if hits := idx.Definition(main, member); len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != decl {
				t.Fatalf("extension %s: %v", test.ext, hits)
			}
			if refs := idx.References(lib, decl, false); len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start != member {
				t.Fatalf("extension refs %s: %+v", test.ext, refs)
			}
			member.Character += 4
			var got []string
			for _, item := range idx.Complete(main, call, member) {
				got = append(got, item.Label)
			}
			if !slices.Equal(got, test.items) {
				t.Fatalf("completion %s: %v, want %v", test.ext, got, test.items)
			}
			if _, _, _, err := idx.RenameSites(t.Context(), main, use, "Stable"); err == nil {
				t.Fatal("uppercase changes the meaning of a case binder")
			}
		}
	}
	check(t, idx)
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
			t.Fatal(uri)
		}
	}
	check(t, restored)
	// Re-evaluate the extracted type in each session without re-parsing the caller.
	if err := restored.Update(lib, []byte(strings.Replace(api, "first: B", "first: A", 1))); err != nil {
		t.Fatal(err)
	}
	if got := restored.Definition(main, pos(t, call, "pet.|showAge")); len(got) != 0 {
		t.Fatalf("stale extension %v", got)
	}
	check(t, idx)
}

func TestScalaRenamePattern(t *testing.T) {
	checkRename(t, "item", map[string]string{"Use.scala": `package demo
case class Box[T](value: T)
object Use {
 def f(box: Box[String]) = box match {
    case Box(|item) if |item != "" => |item.toString
    case Box(item) => item.toString
 }
 def g(item: String) = item
}`})
}

func TestScalaScalarCallDiagnostics(t *testing.T) {
	const main = "file:///Use.scala"
	const lib = "file:///Lib.scala"
	const api = `package demo
object Lib {
 def limit(n: Int): Int = n
 def valid(n: String): Int = 1
 def valid(n: Int): Int = n
}`
	const code = `package demo
object Use {
  val a = Lib.limit("oops")
  val b = Lib.valid("ok")
  val c = Lib.limit(3)
  val d = Unknown.limit(false)
  val e: Boolean = 3
  def f(): String = false
}`
	idx := workspace(t, map[string]string{main: code, lib: api})
	got := idx.TypeProblems(t.Context(), main, []byte(code))
	if len(got) != 3 || got[0].Code != "jvm.argument" || got[0].Range.Start != pos(t, code, "limit(|\"oops\"") || got[1].Code != "jvm.assignment" || got[2].Code != "jvm.return" {
		t.Fatalf("%+v", got)
	}
	fixed := strings.NewReplacer("\"oops\"", "42", "Boolean = 3", "Boolean = true", "String = false", "String = \"ok\"").Replace(code)
	if err := idx.Update(main, []byte(fixed)); err != nil {
		t.Fatal(err)
	}
	if got := idx.TypeProblems(t.Context(), main, []byte(fixed)); len(got) != 0 {
		t.Fatalf("stale diagnostics %v", got)
	}
}

func TestScalaPatternVisibility(t *testing.T) {
	const uri = "file:///src/Inspect.scala"
	const api = `package demo
case class Entry(id: Int)
object Extra {
  extension (e: Entry) def describe: String = e.id.toString
}`
	const caller = `package demo
object Inspect {
  def run(x: Any) = x match {
    case item: Entry => item.describe
    case item => item.describe
  }
}`
	check := func(text string, expect bool) {
		t.Helper()
		idx := workspace(t, map[string]string{uri: text, "file:///src/Other.scala": api})
		typed := pos(t, text, "Entry => item.|describe")
		if got := idx.Definition(uri, typed); (len(got) == 1) != expect {
			t.Fatalf("extension import visibility %v", got)
		}
		other := pos(t, text, "case item => item.|describe")
		if got := idx.Definition(uri, other); len(got) > 0 {
			t.Fatalf("case type leaked %v", got)
		}
	}
	check(caller, false)
	check(strings.Replace(caller, "package demo", "package demo\nimport Extra.describe", 1), true)
	check(strings.Replace(caller, "package demo", "package demo\nimport Extra.*", 1), true)
}
