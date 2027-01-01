package lexical

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func pyNavAt(t *testing.T, source, needle string, offset int) protocol.Position {
	t.Helper()
	i := strings.Index(source, needle)
	if i < 0 {
		t.Fatalf("missing %q", needle)
	}
	prefix := source[:i+offset]
	return protocol.Position{Line: uint32(strings.Count(prefix, "\n")), Character: uint32(len(prefix) - 1 - strings.LastIndex(prefix, "\n"))}
}

func pyNavCheck(t *testing.T, sites []protocol.Location, want ...string) {
	t.Helper()
	var got []string
	for _, site := range sites {
		name := site.URI[strings.LastIndex(site.URI, "/")+1:]
		got = append(got, fmt.Sprintf("%s:%d:%d", name, site.Range.Start.Line, site.Range.Start.Character))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestPythonExplicitUnionNavigation(t *testing.T) {
	const lib = `class Base:
    def common(self): pass
class Red(Base):
    def draw(self): pass
class Blue(Base):
    def draw(self): pass
class Other: pass
class Noise:
    def draw(self): pass
`
	const src = `from typing import Union as Both
import typing as t
from lib import Red as Left, Blue, Other
import lib

def one(p: Left | Blue):
    p.draw()
    p.common()
    if isinstance(p, Left):
        p.draw()

def two(v: Both[Left, Blue]): v.draw()
def three(x: t.Union[lib.Blue, Left]): x.draw()
def incomplete(b: Left | Other): b.draw()
def unknown(c: Left | Absent): c.draw()
def repeated(r: (Left | Blue) | Left): r.draw()
def changed(z: Left | Blue):
    z = object()
    z.draw()
def dynamic(flag):
    d = Left() if flag else Blue()
    d.draw()
`
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	old := New("/p")
	cached := New("/q")
	for i, name := range []string{"lib.py", "call.py"} {
		text := []string{lib, src}[i]
		if err := old.Update("file:///p/"+name, []byte(text)); err != nil {
			t.Fatal(err)
		}
		key := indexcache.Key{byte(i + 1)}
		old.Save("file:///p/"+name, cache, key)
		cache.Flush()
		if !cached.Restore("file:///q/"+name, cache, key) {
			t.Fatal("restore", name)
		}
	}
	for prefix, idx := range map[string]*Index{"file:///p/": old, "file:///q/": cached} {
		main := prefix + "call.py"
		lookup := func(token string) []protocol.Location {
			return idx.PythonDefinition(main, pyNavAt(t, src, token, 2), nil)
		}
		for _, token := range []string{"p.draw", "v.draw", "r.draw"} {
			pyNavCheck(t, lookup(token), "lib.py:3:8", "lib.py:5:8")
		}
		pyNavCheck(t, lookup("x.draw"), "lib.py:5:8", "lib.py:3:8")
		pyNavCheck(t, lookup("p.common"), "lib.py:1:8")
		pyNavCheck(t, idx.PythonTypeDefinition(main, pyNavAt(t, src, "p.draw", 0), nil), "lib.py:2:6", "lib.py:4:6")
		pyNavCheck(t, idx.PythonDefinition(main, pyNavAt(t, src, "        p.draw", 10), nil), "lib.py:3:8")
		for _, token := range []string{"b.draw", "c.draw", "z.draw", "d.draw"} {
			pyNavCheck(t, lookup(token))
		}
		// A set-valued navigation must not relax refactoring.
		pyNavCheck(t, idx.Definition(main, pyNavAt(t, src, "p.draw", 2)))
		if err := idx.Update(prefix+"lib.py", []byte(strings.Replace(lib, "class Blue", "class Renamed", 1))); err != nil {
			t.Fatal(err)
		}
		pyNavCheck(t, lookup("p.draw"))
	}
}

func TestPythonImplementationReceiverAndRoots(t *testing.T) {
	const main = "file:///p/caller.py"
	const api = `class Job:
    def run(self): pass
class Child(Job): pass
`
	const src = `from api import Child, Job
def f(c: Child, j: Job):
    c.run()
    j.run()
`
	const derived = `from api import Child as Via, Job
class A(Via):
    def run(self): pass
class B(Job):
    def run(self): pass
class Noise:
    def run(self): pass
class Grand(A): pass
class Sibling(Noise):
    def run(self): pass
`
	idx := New("/p", "/q")
	for path, text := range map[string]string{"p/api.py": api, "p/caller.py": src, "p/derived.py": derived, "q/api.py": api, "q/derived.py": derived} {
		if err := idx.Update("file:///"+path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	find := func(needle string, offset int) []protocol.Location {
		return idx.PythonImplementations(t.Context(), main, pyNavAt(t, src, needle, offset), nil, nil)
	}
	pyNavCheck(t, find("c.run", 2), "derived.py:2:8")
	pyNavCheck(t, find("j.run", 2), "derived.py:2:8", "derived.py:4:8")
	pyNavCheck(t, find("j: Job", 3), "api.py:2:6", "derived.py:1:6", "derived.py:3:6", "derived.py:7:6")
	pyNavCheck(t, idx.PythonTypeDefinition(main, pyNavAt(t, src, "c.run", 0), nil), "api.py:2:6")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pyNavCheck(t, idx.PythonImplementations(ctx, main, pyNavAt(t, src, "j.run", 2), nil, nil))
	if err := idx.Update("file:///p/derived.py", []byte(strings.Replace(derived, "class A(Via)", "class A(Noise)", 1))); err != nil {
		t.Fatal(err)
	}
	pyNavCheck(t, find("c.run", 2))
}
