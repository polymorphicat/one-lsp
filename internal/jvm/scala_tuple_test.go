package jvm

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestScalaTupleReturns(t *testing.T) {
	const nodes = "file:///demo/Nodes.scala"
	const uri = "file:///demo/Main.scala"
	const node = `package demo
class Cursor { def pos: Int = 1 }
class Other { def pos: Int = 2 }
trait Syntax {
  type Input = Cursor
  sealed trait Result
  case class Found(key: String, next: Input) extends Result
  case class Bad(reason: String, next: Input) extends Result
  object Step {
    def unapply(x: Result) = x match {
      case Found(k,n) => Some((k,n))
      case Bad(k,n) => Some((k,n))
      case _ => None
    }
  }
}
`
	const src = `package demo
class Main extends Syntax {
  def input: Result = ???
  private val (token, rest) = input match {
    case Found(key, n) => (key,n)
    case error: Bad => (error.reason,error.next)
  }
  def read = rest.pos
  def readAgain(x: Result) = x match { case Step(_, last) => last.pos }
  def unsupported(a: Cursor, b: Other) = {
    val (key, next) = input match {
      case Found(k,_) => (k,a)
      case Bad(k,_) => (k,b)
    }
    next.pos
  }
}
`
	idx := workspace(t, map[string]string{nodes: node, uri: src})
	check := func(i *Index, exact bool) {
		t.Helper()
		for _, mark := range []string{"rest.|pos", "last.|pos", "next.|pos"} {
			hits := i.Definition(uri, pos(t, src, mark))
			if mark == "next.|pos" || !exact {
				if len(hits) != 0 {
					t.Errorf("ambiguous %s -> %v", mark, hits)
				}
			} else if len(hits) != 1 || hits[0].URI != nodes || hits[0].Range.Start != pos(t, node, "Cursor { def |pos") {
				t.Errorf("%s -> %v", mark, hits)
			}
		}
	}
	check(idx, true)
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	restored := New()
	for _, path := range []string{nodes, uri} {
		key := indexcache.For(path, [32]byte{})
		idx.Save(path, cache, key)
		cache.Flush()
		if !restored.Restore(path, cache, key) {
			t.Fatal(path)
		}
	}
	check(restored, true)
	if err := restored.Update(nodes, []byte(strings.Replace(node, "reason: String, next: Input", "reason: String, next: Other", 1))); err != nil {
		t.Fatal(err)
	}
	check(restored, false)
	check(idx, true)
}
