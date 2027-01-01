package jvm

import (
	"slices"
	"strings"
	"testing"
)

func TestScalaNavigation(t *testing.T) {
	const api = "file:///src/domain/Widget.scala"
	const src = "file:///src/app/Main.scala"
	const other = "file:///src/app/Use.java"
	const kt = "file:///src/tools/Tool.kt"
	files := map[string]string{
		api: `package domain
trait Named { def id(): String }
case class Widget(name: String) extends Named {
  def id(): String = name
  def next(): Widget = this
}
object Widget {
  def make(n: Int): Widget = new Widget("id")
  def make(n: String): Widget = new Widget(n)
}
enum Shade:
  case Red, Blue`,
		src: `package app
import domain.{Widget => W, Named, Shade}
import tools.Tool
object Main {
  val w: W = W.make(1)
  def use(a: W): String = a.next().id()
  def java(u: Use): String = u.text()
  def kt(t: Tool) = t.read()
  def pick = Shade.Blue
  def local = { val w = new Tool(); w.read() }
}`,
		other: `package app;
import domain.Widget;
class Use { String text() { return new Widget("abc").id(); } }`,
		kt: `package tools
import domain.Widget
class Tool {
 fun read() = Widget.make("ok").id()
}`,
	}
	idx := workspace(t, files)
	selector := pos(t, files[src], "{|Widget =>")
	selected := idx.Definition(src, selector)
	if len(selected) != 2 {
		t.Fatalf("renamed class and companion import: %v", selected)
	}
	for _, mark := range []string{"case class |Widget", "object |Widget"} {
		want := pos(t, files[api], mark)
		if !slices.ContainsFunc(selected, func(l Location) bool { return l.URI == api && l.Range.Start == want }) ||
			!slices.ContainsFunc(idx.References(api, want, false), func(l Location) bool { return l.URI == src && l.Range.Contains(selector) }) {
			t.Errorf("missing import binding for %s: %v", mark, selected)
		}
	}
	for _, c := range []struct{ from, query, to, want string }{
		{src, "w: |W", api, "case class |Widget"},
		{src, "= |W.make", api, "object |Widget"},
		{src, "W.|make(1)", api, "def |make(n: Int)"},
		{src, "a.next().|id", api, "def |id(): String ="},
		{src, "u.|text", other, "String |text"},
		{src, "t.|read()", kt, "fun |read"},
		{src, "Shade.|Blue", api, "Red, |Blue"},
		{src, "; w.|read", kt, "fun |read"},
		{other, "new |Widget", api, "case class |Widget"},
		{other, ").|id()", api, "def |id(): String ="},
		{kt, "Widget.|make", api, "def |make(n: String)"},
		{kt, ").|id()", api, "def |id(): String ="},
	} {
		p := pos(t, files[c.from], c.query)
		want := pos(t, files[c.to], c.want)
		hits := idx.Definition(c.from, p)
		if len(hits) != 1 || hits[0].URI != c.to || hits[0].Range.Start != want {
			t.Errorf("%s %s -> %+v, want %s %+v", c.from, c.query, hits, c.to, want)
			continue
		}
		if !slices.ContainsFunc(idx.References(c.to, want, false), func(l Location) bool { return l.URI == c.from && l.Range.Contains(p) }) {
			t.Errorf("no reverse reference %s %s", c.from, c.query)
		}
	}
	if h := idx.Hover(src, pos(t, files[src], "W.|make")); h == nil || !strings.Contains(h.Contents, "scala\n") {
		t.Fatal(h)
	}
}

func TestScalaImportsAndScope(t *testing.T) {
	const api = "file:///types/Types.scala"
	const main = "file:///app/M.scala"
	files := map[string]string{
		api: "package org\npackage lib\nclass A\nclass B\nclass C",
		main: `package app
import org.lib.{A as Alias, B}
import org.lib.C
object M:
  def f(a: Alias, b: B, c: C) = a
  def g = { import org.lib.A; new A() }
  def h = new A()
`,
	}
	idx := workspace(t, files)
	for _, c := range []struct{ at, name string }{{"a: |Alias", "A"}, {"b: |B", "B"}, {"c: |C", "C"}} {
		hits := idx.Definition(main, pos(t, files[main], c.at))
		if len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != pos(t, files[api], "class |"+c.name) {
			t.Errorf("%s: %+v", c.at, hits)
		}
	}
	if hits := idx.Definition(main, pos(t, files[main], "h = new |A")); len(hits) != 0 {
		t.Fatal("leaked local import", hits)
	}
}

func TestScalaCompanionImportTargets(t *testing.T) {
	const api = "file:///src/domain/Board.scala"
	const caller = "file:///src/app/Main.scala"
	const model = `package domain
class Board[A]
object Board {def make = new Board[Int]}
trait View
object View
class Lone
object Only
object Holder {
  class Nested
  object Nested
}`
	const use = `package app
import domain.Board
import domain.Board.make
import domain.{View, Lone, Only}
import domain.Holder.Nested
object Main {
  val a: Board[Int] = new Board[Int]
  val b = Board.make
  val factory = Board
  val nested = new Nested
  def local = { import domain.{View => V}; val c: V = ???; V }
}`
	idx := workspace(t, map[string]string{
		api: model, caller: use,
		"file:///src/wrong/Board.scala": "package wrong\nclass Board[A]\nobject Board",
	})
	for _, tc := range []struct {
		query        string
		declarations []string
	}{
		{"import domain.|Board\n", []string{"class |Board", "object |Board"}},
		{"import domain.|Board.make", []string{"object |Board"}},
		{"import domain.Board.|make", []string{"def |make"}},
		{"import domain.{|View", []string{"trait |View", "object |View"}},
		{"View, |Lone", []string{"class |Lone"}},
		{"Lone, |Only", []string{"object |Only"}},
		{"Holder.|Nested", []string{"class |Nested", "object |Nested"}},
		{"a: |Board", []string{"class |Board"}},
		{"new |Board", []string{"class |Board"}},
		{"b = |Board", []string{"object |Board"}},
		{"factory = |Board", []string{"object |Board"}},
		{"new |Nested", []string{"class |Nested"}},
		{"domain.{|View => V", []string{"trait |View", "object |View"}},
		{"c: |V", []string{"trait |View"}},
		{"???; |V", []string{"object |View"}},
	} {
		got := idx.Definition(caller, pos(t, use, tc.query))
		if len(got) != len(tc.declarations) {
			t.Errorf("%s got %v, want %v", tc.query, got, tc.declarations)
			continue
		}
		for _, mark := range tc.declarations {
			target := pos(t, model, mark)
			if !slices.ContainsFunc(got, func(site Location) bool { return site.URI == api && site.Range.Start == target }) {
				t.Errorf("%s missing %s, got %v", tc.query, mark, got)
			}
		}
	}
}

func TestScalaAmbiguousTypeImport(t *testing.T) {
	const caller = "file:///src/Main.scala"
	const use = "import lib.Entry\nobject Main"
	for _, other := range []string{"class Entry", "object Entry"} {
		idx := workspace(t, map[string]string{
			caller:                     use,
			"file:///src/First.scala":  "package lib\nclass Entry",
			"file:///src/Second.scala": "package lib\n" + other,
		})
		if hits := idx.Definition(caller, pos(t, use, "lib.|Entry")); len(hits) != 0 {
			t.Errorf("different source units do not establish a companion: %v", hits)
		}
	}
}
