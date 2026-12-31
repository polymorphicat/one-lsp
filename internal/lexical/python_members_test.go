package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const pyBase = `__all__ = ("Worker", "run")
def run(): pass
def hidden(): pass
class Worker:
    def send(self, count: int, label: str): pass
    def run(self): pass
`
const pyClient = `from pkg import run
from pkg import api
class Client(api.Worker):
    def run(self):
        run()
        super().run()
        self.send(3, 'ok')

client = Client()
`

func TestPythonMemberCacheRootsAndReexports(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const caller = "from client import client as service\nservice.send(4, '🐍')\n"
	files := []struct{ file, text string }{
		{"pkg/__init__.py", "from pkg.api import *\n"},
		{"pkg/api/__init__.py", "from .worker import *\n"},
		{"pkg/api/worker.py", pyBase},
		{"client.py", pyClient},
		{"use.py", caller},
	}
	src := New("/old")
	for i, f := range files {
		uri := "file:///old/" + f.file
		if err := src.Update(uri, []byte(f.text)); err != nil {
			t.Fatal(err)
		}
		src.Save(uri, cache, indexcache.Key{byte(i + 1)})
	}
	cache.Flush()
	both := New("/left", "/right")
	for _, dir := range []string{"left", "right"} {
		for i, f := range files {
			if !both.Restore("file:///"+dir+"/"+f.file, cache, indexcache.Key{byte(i + 1)}) {
				t.Fatal("restore", f.file)
			}
		}
	}
	if err := both.Update("file:///right/pkg/api/worker.py", []byte("\n"+pyBase)); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"old", "left", "right"} {
		idx, shift := both, uint32(0)
		if dir == "old" {
			idx = src
		}
		if dir == "right" {
			shift = 1
		}
		base := "file:///" + dir + "/"
		decl := base + "pkg/api/worker.py"
		for _, tt := range []struct {
			file              string
			line, col, target uint32
		}{
			{"client.py", 4, 8, 1}, // module function, not the enclosing method
			{"client.py", 5, 16, 5},
			{"client.py", 6, 13, 4},
			{"use.py", 1, 8, 4},
		} {
			hits := idx.Definition(base+tt.file, protocol.Position{Line: tt.line, Character: tt.col})
			if len(hits) != 1 || hits[0].URI != decl || hits[0].Range.Start.Line != shift+tt.target {
				t.Errorf("%s %+v: %v", dir, tt, hits)
			}
		}
		refs := idx.References(t.Context(), decl, protocol.Position{Line: shift + 4, Character: 8}, false)
		if len(refs) != 2 || refs[0].URI != base+"client.py" || refs[1].URI != base+"use.py" {
			t.Errorf("references in %s: %v", dir, refs)
		}
	}
}

func TestPythonRestrictedBindings(t *testing.T) {
	for _, tt := range []struct {
		name, code string
		want       int
	}{
		{"private name", "from api import *\n§hidden()", -1},
		{"explicit hidden name", "from api import hidden\n§hidden()", 2},
		{"public name", "from api import *\n§run()", 1},
		{"missing module", "from absent import Worker\nWorker().§send(1,'hi')", -1},
		{"different class", "from api import Worker\nclass Other: pass\nOther().§send(3,'ok')", -1},
		{"missing member", "from api import Worker\nWorker().§absent()", -1},
		{"module mismatch", "import loop as api\napi.§run()", -1},
		{"unresolved parent", "from absent import Worker\nclass Child(Worker): pass\nChild().§send(1,'hi')", -1},
		{"star method", "from api import *\nWorker().§send(1,'hi')", 4},
		{"replaced import", "from api import Worker\nWorker = missing\nWorker().§send()", -1},
		{"unbound method", "from api import Worker\nclass X(Worker):\n    @staticmethod\n    def fn(self): self.§send()", -1},
		{"shadowed super", "from api import Worker\nclass X(Worker):\n    def fn(self,super): super().§run()", -1},
		{"reassigned", "from api import Worker\na=Worker()\na=other\na.§send()", -1},
		{"parameter default", "from api import Worker\ncurrent=Worker()\ndef go(a=current): a.§send()", 4},
		{"cyclic import", "from loop import *\n§other()", -1},
		{"different method", "from api import Worker\nclass X(Worker):\n    def run(self): pass\nX().§run()", -2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, after, _ := strings.Cut(tt.code, "§")
			idx := New("/demo")
			for f, src := range map[string]string{"api.py": pyBase, "main.py": before + after + "\n", "loop.py": "from another import *", "another.py": "from loop import *"} {
				if err := idx.Update("file:///demo/"+f, []byte(src)); err != nil {
					t.Fatal(err)
				}
			}
			defs := idx.Definition("file:///demo/main.py", renamePosition(before))
			if tt.want == -1 && len(defs) == 0 {
				return
			}
			wantFile, wantLine := "api.py", tt.want
			if tt.want == -2 {
				wantFile, wantLine = "main.py", 2
			}
			if len(defs) != 1 || defs[0].URI != "file:///demo/"+wantFile || int(defs[0].Range.Start.Line) != wantLine {
				t.Fatalf("want %s:%d, got %v", wantFile, wantLine, defs)
			}
		})
	}
}

func TestPythonMethodArguments(t *testing.T) {
	const api = `class Mail:
    def __init__(self, priority: int): pass
    def send(self, retries: int, label: str): pass
    @staticmethod
    def pick(value: int): pass
    @classmethod
    def start(cls, key: str): pass
    @custom
    def dynamic(self,key: int): pass
`
	const use = `from api import Mail
m = Mail(4)
m.send(3, "ok")
Mail.send(m, 3, "ok")
Mail.start("ok")
m.pick(9)
m.dynamic("unknown")
m = Mail("bad")
Mail(1).send("bad", "ok")
Mail.send(m, "bad", "ok")
Mail.start(123)
Mail.pick("bad")
def f(mail:Mail): mail.send(label=1, retries=2)
`
	idx := New("/demo")
	if err := idx.Update("file:///demo/api.py", []byte(api)); err != nil {
		t.Fatal(err)
	}
	const src = "file:///demo/main.py"
	if err := idx.Update(src, []byte(use)); err != nil {
		t.Fatal(err)
	}
	var lines []uint32
	for _, d := range idx.PythonProblems(t.Context(), src) {
		if d.Code != "reportArgumentType" {
			t.Error(d)
		}
		lines = append(lines, d.Range.Start.Line)
	}
	if !slices.Equal(lines, []uint32{7, 8, 9, 10, 11, 12}) {
		t.Errorf("diagnostic lines %v", lines)
	}
}

func TestPythonUnpackingAndLoopScopes(t *testing.T) {
	const api = "file:///demo/api.py"
	const caller = "file:///demo/main.py"
	for _, tt := range []struct {
		name, statement string
		wantLocal       bool
	}{
		{"iteration", "for fn in jobs: §fn()", true},
		{"unpacking", "first, *fn = jobs\n    §fn()", true},
		{"nested pairs", "for x, (y, fn) in jobs: §fn()", true},
		{"tuple target", "(fn, x) = jobs\n    §fn()", true},
		{"generator", "result = (§fn() for fn in jobs)", true},
		{"first iterable", "result = [fn for fn in §fn()]", false},
		{"later iterable", "result = [(fn, tag) for fn in jobs for tag in §fn()]", true},
		{"dictionary", "result = {key: §fn() for key, fn in jobs}", true},
		{"set filter", "result = {fn for _, fn in jobs if §fn()}", true},
		{"no leak", "result = [fn for fn in jobs]\n    §fn()", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, after, _ := strings.Cut("from api import run as fn\ndef start(jobs):\n    "+tt.statement, "§")
			idx := New("/demo")
			for uri, text := range map[string]string{api: pyBase, caller: before + after + "\n"} {
				if err := idx.Update(uri, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			hits := idx.Definition(caller, renamePosition(before))
			want := api
			if tt.wantLocal {
				want = caller
			}
			if len(hits) != 1 || hits[0].URI != want || tt.wantLocal && hits[0].Range.Start.Line != 2 {
				t.Fatalf("wanted %s, got %v", want, hits)
			}
		})
	}
}
