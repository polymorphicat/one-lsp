package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonSharedMembersAfterEdits(t *testing.T) {
	const api = pyBase + `
class Left(Worker): pass
class Right(Worker): pass
class Pool:
    class Manager:
        def __enter__(self):
            return Worker()
        def __exit__(self, *args):
            pass
`
	const caller = `import copy
from api import Left, Right, Worker
from suite import Base

class Example(Base):
    def setUp(self):
        self.worker = Worker()
    def test_start(self):
        self.worker.send(1, "ok")

class Child(Worker):
    def send(self, n, text):
        other = copy.copy(self)
        return super(Child, other).send(n, text)

def select(flag):
    if flag:
        worker = Left()
    else:
        worker = Right()
    worker.send("bad", "ok")

class Queue:
    def __init__(self):
        self.worker = Worker()
    def duplicate(self):
        return self.__class__()
    def ready(self):
        return self.duplicate()
    def submit(self, flag):
        q = self.ready() if flag else self.duplicate()
        if flag:
            q = q.duplicate()
        q.worker.send(1, "ok")

from api import Pool
with Pool.Manager() as job:
    job.send(1, "ok")
`
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	files := []struct{ name, src string }{
		{"api.py", api},
		{"caller.py", caller},
		{"suite.py", "import unittest\nclass Base(unittest.TestCase): pass\n"},
	}
	for _, pass := range []string{"cold", "warm"} {
		idx := New("/" + pass)
		root := "file:///" + pass + "/"
		update := func(name, code string) {
			t.Helper()
			if err := idx.Update(root+name, []byte(code)); err != nil {
				t.Fatal(err)
			}
		}
		for i, f := range files {
			uri, key := root+f.name, indexcache.Key{byte(i + 1)}
			if pass == "cold" {
				update(f.name, f.src)
				idx.Save(uri, cache, key)
			} else if !idx.Restore(uri, cache, key) {
				t.Fatal("restore", f.name)
			}
		}
		cache.Flush()
		check := func(lines ...uint32) {
			t.Helper()
			pos := protocol.Position{Line: 4, Character: 8}
			refs := idx.References(t.Context(), root+"api.py", pos, false)
			var got []uint32
			for _, r := range refs {
				got = append(got, r.Range.Start.Line)
				hits := idx.Definition(r.URI, r.Range.Start)
				if r.URI != root+"caller.py" || len(hits) != 1 || hits[0].URI != root+"api.py" || hits[0].Range.Start != pos {
					t.Errorf("%s round trip %v to %v", pass, r, hits)
				}
			}
			if !slices.Equal(got, lines) {
				t.Errorf("%s reference lines %v, want %v", pass, got, lines)
			}
			problems := idx.PythonProblems(t.Context(), root+"caller.py")
			if slices.Contains(lines, 20) {
				if len(problems) != 1 || problems[0].Range.Start.Line != 20 || problems[0].Code != "reportArgumentType" {
					t.Errorf("%s argument check %v", pass, problems)
				}
			} else if len(problems) != 0 {
				t.Errorf("%s stale diagnostics %v", pass, problems)
			}
		}
		check(8, 13, 20, 33, 37)
		update("api.py", strings.Replace(api, "Right(Worker): pass", "Right(Worker):\n    def send(self, n, text): pass", 1))
		check(8, 13, 33, 37)
		if hits := idx.Definition(root+"caller.py", protocol.Position{Line: 20, Character: 11}); len(hits) != 0 {
			t.Errorf("%s ambiguous branch picked %v", pass, hits)
		}
		update("api.py", strings.Replace(api, "__enter__", "other", 1))
		check(8, 13, 20, 33)
		update("api.py", api)
		update("suite.py", "class Base: pass\n")
		check(13, 20, 33, 37)
		update("suite.py", files[2].src)
		update("caller.py", strings.Replace(caller, "q = q.duplicate()", "q = q.unsupported()", 1))
		check(8, 13, 20, 37)
		update("caller.py", caller)
		check(8, 13, 20, 33, 37)
	}
}
