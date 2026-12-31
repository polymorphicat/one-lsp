package jvm

import "testing"

func TestScalaGenericApplyPattern(t *testing.T) {
	const api = "file:///demo/Protocol.scala"
	const src = "file:///demo/Client.scala"
	const types = `package demo
class Cursor { def pos: Int = 1; def set(i: Int): Unit = () }
class Other { def pos: Int = 2 }
class T { def pos: Int = 3 }
trait Protocol {
  trait Outcome[A, B]
  case class Ok[V, W](value: V, code: W) extends Outcome[W, V]
  class Task[+X] { def apply(index: Int): Outcome[Other, X] = ??? }
}
`
	const app = `package demo
trait Client extends Protocol {
  def call[T <: Cursor](p: => Task[T]) = p(1) match {
    case Ok(v, code) => v set v.pos + code.pos
  }
  def plain(t: Outcome[Other, Cursor]) = t match {
    case Ok(v, code) => v.pos
  }
  def unknown[T](p: => Task[T]) = p(1) match {
    case Ok(x, _) => x.pos
  }
}
`
	idx := workspace(t, map[string]string{api: types, src: app})
	for _, tc := range []struct{ at, want string }{
		{"v |set v.pos", "def |set"},
		{"v set v.|pos", "Cursor { def |pos"},
		{"code.|pos", "Other { def |pos"},
		{"=> v.|pos", "Cursor { def |pos"},
		{"x.|pos", ""},
	} {
		hits := idx.Definition(src, pos(t, app, tc.at))
		if tc.want == "" && len(hits) > 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != pos(t, types, tc.want)) {
			t.Errorf("%s -> %v want %s", tc.at, hits, tc.want)
		}
	}
}

func TestScalaSpecializedCallbacks(t *testing.T) {
	const library = "file:///demo/Library.scala"
	const src = "file:///demo/Client.scala"
	const api = `package demo
trait Source { abstract class Part { def label: String } }
trait Rich extends Source { case class Entry(label: String) extends Part }
trait Grammar {
  type Elem
  class Stream[T] { def ^^[R](f: T => R): Stream[R] = ??? }
  def accept(item: Elem): Stream[Elem] = ???
  def accept[X](items: X)(implicit as: X => List[Elem]): Stream[List[Elem]] = ???
  def select(test: String): Stream[Elem] = ???
  def selectBy(s: String, p: Elem => Boolean) = select(s)
}
trait Parts extends Grammar {
  type Items <: Source
  val input: Items
  type Elem = input.Part
}
`
	const app = `package demo
trait Client extends Parts {
  type Items <: Rich
  import input.Entry
  def item(s: String) = accept(Entry(s)) ^^ (_.label)
  def query = selectBy("text", _ => true) ^^ (_.label)
  def notKnown(x: Any) = accept(x)
}
trait Chars extends Grammar {
  type Elem = Char
  def from(s: String) = accept(s.toList)
  def wrong(s: String) = accept(s.toList) ^^ (_.label)
}
`
	idx := workspace(t, map[string]string{library: api, src: app})
	for _, tc := range []struct{ at, want string }{
		{"= |accept(Entry", "def |accept(item:"},
		{"= |accept(s.toList)", "def |accept[X]"},
		{"Entry(s)) ^^ (_.|label", "Part { def |label"},
		{"true) ^^ (_.|label", "Part { def |label"},
		{"= |accept(x)", ""},
		{"s.toList) ^^ (_.|label", ""},
	} {
		hits := idx.Definition(src, pos(t, app, tc.at))
		if tc.want == "" && len(hits) > 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != library || hits[0].Range.Start != pos(t, api, tc.want)) {
			t.Errorf("%s -> %v want %s", tc.at, hits, tc.want)
		}
	}
}
