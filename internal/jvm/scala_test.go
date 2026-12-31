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
	for _, c := range []struct{ from, query, to, want string }{
		{src, "{|Widget =>", api, "case class |Widget"},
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
