package jvm

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestScalaCompanionDispatch(t *testing.T) {
	const api = "file:///app/Catalog.scala"
	const caller = "file:///app/Use.scala"
	const source = `package app
trait View { def fromView: Int = 1 }
trait Builder { def fromBuilder: Int = 2 }
class Catalog extends View {
  def label(value: Int): String = "row"
  def instanceOnly: Int = 7
  def same(value: Int): Int = value
  def read: Int = same(1)
}
object Catalog extends Builder {
  def label(value: String): String = value
  def factoryOnly: Int = 1
  def same(value: Int): Int = value + 1
  def read: Int = same(2)
}
class Plain { def only: Int = 1 }
object Factory { def newCatalog: Catalog = new Catalog }
`
	const use = `package app
object Use {
  def test(c: Catalog) = {
    val n = c.same(1)
    val m = Catalog.same(2)
    c.fromView
    Catalog.fromBuilder
    c.label(1)
    Catalog.label("in")
    Factory.newCatalog.instanceOnly
    Catalog.instanceOnly
    c.factoryOnly
    c.fromBuilder
    Catalog.fromView
    Catalog.label(1)
    c.label("in")
    Plain.only
    Plain.missing
  }
}
`
	idx := workspace(t, map[string]string{api: source, caller: use})
	for _, tc := range []struct{ at, definition string }{
		{"c.|same", "def |same(value: Int): Int = value\n"},
		{"Catalog.|same", "def |same(value: Int): Int = value +"},
		{"c.|fromView", "def |fromView"}, {"Catalog.|fromBuilder", "def |fromBuilder"},
		{"c.|label(1)", "def |label(value: Int)"}, {"Catalog.|label(\"in\")", "def |label(value: String)"},
		{"newCatalog.|instanceOnly", "def |instanceOnly"},
		{"    Catalog.|instanceOnly", ""}, {"c.|factoryOnly", ""}, {"c.|fromBuilder", ""}, {"Catalog.|fromView", ""},
		{"Catalog.|label(1)", ""}, {"c.|label(\"in\")", ""}, {"Plain.|only", ""}, {"Plain.|missing", ""},
	} {
		at := pos(t, use, tc.at)
		hits := idx.Definition(caller, at)
		if tc.definition == "" {
			if len(hits) > 0 {
				t.Errorf("wrong jump %s: %+v", tc.at, hits)
			}
			if hover := idx.Hover(caller, at); hover != nil {
				t.Errorf("unexpected hover for %s: %v", tc.at, hover)
			}
			continue
		}
		want := pos(t, source, tc.definition)
		if len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != want {
			t.Errorf("%s -> %v; want %s", tc.at, hits, tc.definition)
			continue
		}
		refs := idx.References(api, want, false)
		if !slices.ContainsFunc(refs, func(hit Location) bool { return hit.URI == caller && hit.Range.Contains(at) }) {
			t.Errorf("missing reverse reference to %s: %v", tc.at, refs)
		}
	}
	for _, tc := range []struct{ at, definition string }{
		{"= |same(1)", "def |same(value: Int): Int = value\n"},
		{"= |same(2)", "def |same(value: Int): Int = value +"},
	} {
		hits := idx.Definition(api, pos(t, source, tc.at))
		if len(hits) != 1 || hits[0].Range.Start != pos(t, source, tc.definition) {
			t.Errorf("unqualified %s -> %+v", tc.at, hits)
		}
	}
	for _, tc := range []struct{ at, want, exclude string }{
		{"c.|same", "fromView", "fromBuilder"}, {"Catalog.|same", "fromBuilder", "fromView"}, {"Plain.|only", "", "only"},
	} {
		var labels []string
		for _, item := range idx.Complete(caller, use, pos(t, use, tc.at)) {
			labels = append(labels, item.Label)
		}
		if (tc.want != "" && !slices.Contains(labels, tc.want)) || slices.Contains(labels, tc.exclude) {
			t.Errorf("completion %s: %v", tc.at, labels)
		}
	}
}

func TestScalaNamedDispatch(t *testing.T) {
	const api = "file:///app/Network.scala"
	const src = "file:///app/Main.scala"
	const code = `package app
object Network {
  def connect(port: Int = 80, name: String): Int = port
  def pick(index: Int, key: String): Int = index
  def pick(text: String, count: Int): String = text
}
`
	const use = `package app
object Main {
  val name = "hello"
  val x: Int = Network.connect(name = "ok")
  val y: Int = Network.connect(name = name, port = 80)
  val n: Int = Network.pick(key = "key", index = 7)
  val r: String = Network.pick(count = 3, text = "ok")
  val invalid = Network.connect(name = 7)
  val unknown = Network.connect(noSuch = "bad")
  val duplicate = Network.connect(name = "hi", name = "again")
}
`
	idx := workspace(t, map[string]string{api: code, src: use})
	for _, tc := range []struct{ at, target string }{
		{"|connect(name = \"ok\")", "def |connect"},
		{"|connect(name = name", "def |connect"},
		{"|pick(key = ", "def |pick(index:"},
		{"|pick(count = ", "def |pick(text:"},
		{"|key = \"key\"", "Int, |key: String"},
		{"|name = name", "80, |name: String"},
		{"|connect(name = 7)", ""}, {"|connect(noSuch", ""}, {"|connect(name = \"hi\"", ""},
	} {
		hits := idx.Definition(src, pos(t, use, tc.at))
		if tc.target == "" {
			if len(hits) > 0 {
				t.Errorf("wrong jump %s -> %v", tc.at, hits)
			}
			continue
		}
		if len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != pos(t, code, tc.target) {
			t.Errorf("%s -> %v, want %s", tc.at, hits, tc.target)
		}
	}
	if hits := idx.Definition(src, pos(t, use, "name = |name,")); len(hits) != 1 || hits[0].URI != src || hits[0].Range.Start != pos(t, use, "val |name") {
		t.Errorf("supplied value shadowed: %v", hits)
	}
	var got []string
	for _, d := range idx.TypeProblems(t.Context(), src, []byte(use)) {
		got = append(got, d.Code+":"+strings.TrimSpace(strings.Split(use, "\n")[d.Range.Start.Line]))
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "jvm.argument:val invalid") {
		t.Fatalf("wrong argument diagnostics: %v", got)
	}
}

func TestScalaScopedMembersAndCallback(t *testing.T) {
	const types = "file:///engine/data/Reader.scala"
	const base = "file:///engine/Grammar.scala"
	const call = "file:///engine/inner/Use.scala"
	const input = `package engine.data
class Reader { def first: Int = 1; def rest: Reader = this }
object Reader { def start: Reader = new Reader }
`
	const grammar = `package engine
import data.Reader
trait Grammar {
 type Input = Reader
 case class Step(id: Int, next: Input)
 def run(f: Input => Int): Int = f(Reader.start)
 class Token
 def Token(f: Input => Int): Token = new Token
 def value(i: Int): String = "int"
 def value(i: String): String = i
}
`
	const use = `package engine
package inner
import data.Reader.start
trait Use extends Grammar {
 class T extends super.Token
 class Nested {
    val row = run { in => in.first }
    val t = Token { in => in.rest.first }
    def pair(x: (Step, Step)) = x match {
      case (a @ Step(_, left), b @ Step(_, right)) => left.first + right.first
    }
    def unknown(x: Any) = value(x)
 }
}
`
	idx := workspace(t, map[string]string{types: input, base: grammar, call: use})
	for _, c := range []struct{ mark, uri, want string }{
		{"data.|Reader.start", types, "object |Reader"},
		{"Reader.|start", types, "def |start"},
		{"extends |Grammar", base, "trait |Grammar"},
		{"super.|Token", base, "class |Token"},
		{"= |Token {", base, "def |Token"},
		{"in.|first", types, "def |first"},
		{"=> |in.first", call, "run { |in =>"},
		{"in.|rest", types, "def |rest"},
		{"left.|first", types, "def |first"},
		{"right.|first", types, "def |first"},
	} {
		dst := idx.Definition(call, pos(t, use, c.mark))
		want := pos(t, map[string]string{types: input, base: grammar, call: use}[c.uri], c.want)
		if len(dst) != 1 || dst[0].URI != c.uri || dst[0].Range.Start != want {
			t.Errorf("%s -> %+v, want %s", c.mark, dst, c.want)
		}
	}
	if got := idx.Definition(call, pos(t, use, "= |value(x)")); len(got) != 0 {
		t.Errorf("unresolved overload: %+v", got)
	}
	if err := idx.Update(types, nil); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(call, pos(t, use, "left.|first")); len(got) != 0 {
		t.Errorf("deleted callback receiver: %+v", got)
	}
}

func TestScalaAbstractMemberFallback(t *testing.T) {
	const abstract = "file:///app/Abstract.scala"
	const concrete = "file:///app/Concrete.scala"
	const src = "file:///app/Main.scala"
	const declaration = "package app\ntrait Concrete {class Token}"
	const use = "package app\ntrait Main extends Abstract with Concrete {def run(t: Token): Int=1}"
	idx := workspace(t, map[string]string{abstract: "package app\ntrait Abstract {type Token}", concrete: declaration, src: use})
	at := pos(t, use, "t: |Token")
	check := func(found bool) {
		t.Helper()
		hits := idx.Definition(src, at)
		if !found && len(hits) > 0 || found && (len(hits) != 1 || hits[0].URI != concrete) {
			t.Errorf("concrete present=%v: %v", found, hits)
		}
	}
	check(true)
	if err := idx.Update(concrete, []byte("")); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := idx.Update(concrete, []byte(declaration)); err != nil {
		t.Fatal(err)
	}
	check(true)
}

func TestScalaStableImports(t *testing.T) {
	const lib = "file:///lang/tokens/Source.scala"
	const base = "file:///lang/Parser.scala"
	const app = "file:///lang/Use.scala"
	const tokens = `package lang.tokens
trait Base { class Entry }
trait Rich extends Base { case class Word(chars: String) extends Entry }
trait Other { case class Word(number: Int) }
`
	const parser = `package lang
trait Parser {
  type Source <: tokens.Base
  val input: Source
  type Elem = input.Entry
}
`
	const call = `package lang
import tokens._
trait Use extends Parser {
  type Source <: Rich
  def before(x: Word) = x
  import input.{Word, Entry as Parent}
  def after(x: Word): Parent = x
  def local = { import tokens.{Other as Hidden}; new Hidden {} }
  def noImport(x: Hidden) = x
  var current: Rich
  import current.{Word as Invalid}
  def invalid(x: Invalid) = x
}
trait Separate {
  def skipped(x: Word) = x
  def excluded(x: Hidden) = x
}
`
	idx := workspace(t, map[string]string{lib: tokens, base: parser, app: call})
	for _, tc := range []struct{ from, src, at, to, text, want string }{
		{base, parser, "input.|Entry", lib, tokens, "class |Entry"},
		{app, call, "import |input", base, parser, "val |input"},
		{app, call, "input.{|Word", lib, tokens, "case class |Word(chars"},
		{app, call, "input.{Word, |Entry", lib, tokens, "class |Entry"},
		{app, call, "after(x: |Word", lib, tokens, "case class |Word(chars"},
		{app, call, "): |Parent", lib, tokens, "class |Entry"},
		{app, call, "new |Hidden", lib, tokens, "trait |Other"},
	} {
		hits := idx.Definition(tc.from, pos(t, tc.src, tc.at))
		if len(hits) != 1 || hits[0].URI != tc.to || hits[0].Range.Start != pos(t, tc.text, tc.want) {
			t.Errorf("%s -> %v want %s", tc.at, hits, tc.want)
		}
	}
	for _, at := range []string{"before(x: |Word", "skipped(x: |Word", "excluded(x: |Hidden", "noImport(x: |Hidden", "invalid(x: |Invalid"} {
		if hits := idx.Definition(app, pos(t, call, at)); len(hits) != 0 {
			t.Errorf("scope leak at %s: %v", at, hits)
		}
	}
}

func TestScalaCachedDispatch(t *testing.T) {
	const lib = "file:///model/Stream.scala"
	const src = "file:///model/Use.scala"
	const api = `package model
trait Data {
  case class Row(value: Int)
  class Stream[T] { def map[R](f: T => R): Stream[R] = ??? }
  def rows: Stream[Row]
  def read(f: Row => Int): Int
  def select(limit: Int = 1, text: String): Int = limit
}
`
	const call = `package model
object Use {
  val data: Data = ???
  import data.{Row, read}
  val id = read { item => item.value }
  val value = data.select(text = "yes")
  val wrong = data.select(size = 3)
  val xs = 1 :: 2 :: Nil
  val projected = data.rows.map(_.value)
  val unknown = data.rows.map(_.missing)
}
`
	idx := workspace(t, map[string]string{lib: api, src: call})
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	restored := New()
	for _, uri := range []string{lib, src} {
		key := indexcache.For(uri, [32]byte{})
		idx.Save(uri, cache, key)
		cache.Flush()
		if !restored.Restore(uri, cache, key) {
			t.Fatal(uri)
		}
	}
	for _, index := range []*Index{idx, restored} {
		for _, tc := range []struct{ at, want string }{
			{"data.{|Row", "case class |Row"}, {"= |read {", "def |read"},
			{"item.|value", "Row(|value"}, {"data.|select(text", "def |select"},
			{"select(|text", "1, |text"}, {"data.|select(size", ""},
			{"rows.map(_.|value", "Row(|value"}, {"rows.map(_.|missing", ""},
		} {
			hits := index.Definition(src, pos(t, call, tc.at))
			if tc.want == "" && len(hits) > 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != pos(t, api, tc.want)) {
				t.Errorf("%s: %+v", tc.at, hits)
			}
		}
	}
}

func TestScalaReceiverSafety(t *testing.T) {
	const lib = "file:///app/Library.scala"
	const src = "file:///app/Use.scala"
	const api = `package app
class Data(hidden: Int, val publicName: String) { def get = hidden }
enum Color { case Blue, Red; def index: Int = 0 }
object Factory { def at(limit: Int): Int = limit }
case class Record(next: Data)
`
	const call = `package app
object Use {
  def read(d: Data, c: Color, value: String) = {
    d.hidden
    d.publicName
    Color.index
    Color.Blue
    c.index
    c.Blue
    Factory.at(value)
  }
  def call(r: => Record) = { val input = r; input.next.publicName }
  def test(a: Option[Record], b: Option[Data]) = (a, b) match {
    case (Some(one), Some(two)) => one.next.publicName + two.publicName
  }
}
`
	idx := workspace(t, map[string]string{lib: api, src: call})
	for _, tc := range []struct{ at, want string }{
		{"d.|hidden", ""}, {"d.|publicName", "val |publicName"},
		{"Color.|index", ""}, {"Color.|Blue", "case |Blue"},
		{"c.|index", "def |index"}, {"c.|Blue", ""}, {"Factory.|at(value)", ""},
		{"input.next.|publicName", "val |publicName"},
		{"one.next.|publicName", "val |publicName"}, {"two.|publicName", "val |publicName"},
	} {
		hits := idx.Definition(src, pos(t, call, tc.at))
		if tc.want == "" && len(hits) > 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != lib || hits[0].Range.Start != pos(t, api, tc.want)) {
			t.Errorf("%s -> %v want %s", tc.at, hits, tc.want)
		}
	}
}

func TestScalaExpressionTargets(t *testing.T) {
	const api = "file:///app/Api.scala"
	const src = "file:///app/Use.scala"
	const code = `package app
trait Grammar {
  case class Done[T](value: T, next: Int)
  def Done[V](v: V, index: Int, withCount: Option[Int]): Done[V] = Done(v,index)
}
class Worker { def execute(x: Int): Int = x }
class Task {
  def apply(a: Int): Worker = new Worker
  def execute(x: Int): Int = 7
  def read = this(1) execute 2
}
class Answer
object Answer { def unapply(a: Any): Boolean = true }
`
	const call = `package app
object Use extends Grammar {
  def execute(x: Int): Int = 3
  def run[T](a: T, job: Task, worker: Worker, s: String) = {
    val entry = Done(a, 1, None)
    val x = worker execute 1
    val p = job(2).execute(1)
    val y = missing execute 1
    val z = s"$s"
    entry match { case Answer() => 1 }
  }
}
`
	idx := workspace(t, map[string]string{api: code, src: call})
	for _, tc := range []struct{ at, want string }{
		{"= |Done(a", "def |Done[V]"}, {"worker |execute", "Worker { def |execute"}, {"job(2).|execute", "Worker { def |execute"},
		{"case |Answer", "object |Answer"}, {"missing |execute", ""}, {"= |s\"", ""},
	} {
		hits := idx.Definition(src, pos(t, call, tc.at))
		if tc.want == "" && len(hits) > 0 || tc.want != "" && (len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != pos(t, code, tc.want)) {
			t.Errorf("%s -> %v want %s", tc.at, hits, tc.want)
		}
	}
	hits := idx.Definition(api, pos(t, code, "this(1) |execute"))
	if len(hits) != 1 || hits[0].URI != api || hits[0].Range.Start != pos(t, code, "Worker { def |execute") {
		t.Errorf("infix on apply: %v", hits)
	}
	hits = idx.Definition(src, pos(t, call, "$|s"))
	if len(hits) != 1 || hits[0].URI != src || hits[0].Range.Start != pos(t, call, "Worker, |s:") {
		t.Errorf("interpolated variable: %v", hits)
	}
}
