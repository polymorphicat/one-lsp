package jvm

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func scalaLabels(t *testing.T, idx *Index, uri, src, marker string, want ...string) {
	t.Helper()
	var got []string
	for _, c := range idx.Complete(uri, src, pos(t, src, marker)) {
		got = append(got, c.Label)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %v, want %v", marker, got, want)
	}
}

func TestScalaInheritedAliasCompletion(t *testing.T) {
	const api = "file:///demo/api/Base.scala"
	const uri = "file:///demo/client/Use.scala"
	const base = `package demo
package api
import model._
trait Base {
  type Node = Cell[Int]
  trait Row { def value: Node }
}`
	const src = `package demo.client
import demo.api.Base
class Use extends Base {
  def read(r: Row) = r.value.re
  def readDirect(n: Node) = n.re
}`
	files := map[string]string{
		api: base, uri: src,
		"file:///demo/model/Cell.scala":  "package demo.model\nclass Cell[A] { def readCell: A }\nclass Other[A] { def readOther: A }",
		"file:///demo/client/Node.scala": "package demo.client\ntrait Node { def readUnrelated: Int }",
	}
	idx := workspace(t, files)
	check := func(idx *Index, want string) {
		t.Helper()
		scalaLabels(t, idx, uri, src, "r.value.re|", want)
		scalaLabels(t, idx, uri, src, "n.re|", want)
	}
	check(idx, "readCell")
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	key := indexcache.For(api, [32]byte{})
	idx.Save(api, cache, key)
	cache.Flush()
	idx.Remove(api)
	if !idx.Restore(api, cache, key) {
		t.Fatal("restore")
	}
	check(idx, "readCell")
	if err := idx.Update(api, []byte(strings.Replace(base, "Cell[Int]", "Other[Int]", 1))); err != nil {
		t.Fatal(err)
	}
	check(idx, "readOther")
}

func TestScalaAliasBoundaries(t *testing.T) {
	const uri = "file:///test/Use.scala"
	const src = `package test
class Item { def readItem: Int }
trait A { type T = Item }
trait B { type T = Item }
trait Use extends A with B {
  type Cycle = Next
  type Next = Cycle
  def cycle(n: Cycle) = n.re
  def clash(t: T) = t.re
}`
	idx := workspace(t, map[string]string{uri: src})
	scalaLabels(t, idx, uri, src, "n.re|")
	scalaLabels(t, idx, uri, src, "t.re|")
}

func TestScalaCompanionCompletion(t *testing.T) {
	const uri = "file:///app/Use.scala"
	const src = `package app
import lib.{Cell as C}
object Use {
  def make = C.re
  def read(c: C) = c.re
}`
	idx := workspace(t, map[string]string{
		uri: src,
		"file:///lib/Cell.scala": `package lib
trait Registry { def register: Int }
trait Readable { def readDefault: Int }
class Cell extends Readable { def read: Int }
object Cell extends Registry { def restore: Cell }`,
	})
	scalaLabels(t, idx, uri, src, "C.re|", "register", "restore")
	scalaLabels(t, idx, uri, src, "c.re|", "read", "readDefault")
}

func TestScalaRelativeAndAbsoluteImports(t *testing.T) {
	const uri = "file:///demo/client/Use.scala"
	const src = `package demo
package client
import model._
import _root_.model.{Row as Absolute}
object Use {
  def read(a: Row, b: Absolute) = (a.re, b.re)
  def other = RelativeF
}`
	idx := workspace(t, map[string]string{
		uri:                            src,
		"file:///demo/model/Row.scala": "package demo.model\ntrait Row { def readLocal: Int }\nobject RelativeFactory",
		"file:///model/Row.scala":      "package model\ntrait Row { def readRoot: Int }",
	})
	scalaLabels(t, idx, uri, src, "a.re|", "readLocal")
	scalaLabels(t, idx, uri, src, "b.re|", "readRoot")
	scalaLabels(t, idx, uri, src, "RelativeF|", "RelativeFactory")
}
