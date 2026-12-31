package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonMemberCompletion(t *testing.T) {
	const model = `class Product:
    cost: int
    def compute(self): pass
class Other:
    collision: int
class Repository:
    def __init__(this, item: Product):
        this.current = item
    @property
    def default(self) -> Product | None: ...
    def fetch(self, key) -> "Product": ...
def create() -> Repository: ...
`
	for _, tt := range []struct{ name, source, want string }{
		{"parameter", "def run(p: Item | None): return p.co§", "compute cost"},
		{"quoted", "def run(p: 'Item'): return p.co§", "compute cost"},
		{"optional", "import typing as t\ndef run(p: t.Optional[Item]): return p.co§", "compute cost"},
		{"generic origin", "class Box[T]:\n    count: int\ndef run(p: Box[str]): return p.co§", "count"},
		{"class", "class Catalog(Repo):\n    def get(self): return self.current.co§", "compute cost"},
		{"alias", "def run(r: Repo):\n    p = r.default\n    return p.co§", "compute cost"},
		{"method", "def run(r: Repo): return r.fetch('😀').§", "compute cost"},
		{"method value", "def run(r: Repo): return r.fetch.co§", ""},
		{"factory", "repo = lib.create()\nrepo.fetch(1).co§", "compute cost"},
		{"module", "lib.cre§", "create"},
		{"shadowed", "def run(Item): return Item().co§", ""},
		{"import replaced", "Item = unknown\nItem().co§", ""},
		{"reassigned", "p = Item()\np = unknown()\np.co§", ""},
		{"alias reassigned", "r = Repo()\np = r.current\np = other()\np.co§", ""},
		{"union", "def run(x: Item | Repo): return x.co§", ""},
		{"static method", "class S(Repo):\n    @staticmethod\n    def f(self): return self.cu§", ""},
		{"comment", "p = Item()\n# p.co§", ""},
		{"cyclic bases", "class A(B):\n    cost: int\nclass B(A):\n    count: int\nA().co§", "cost count"},
		{"cyclic alias", "x = x\nx.co§", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			idx := New("/demo")
			const uri = "file:///demo/main.py"
			const imports = "from model import Product as Item, Repository as Repo\nimport model as lib\n"
			before, after, _ := strings.Cut(imports+tt.source, "§")
			src := before + after + "\n"
			for file, code := range map[string]string{uri: src, "file:///demo/model.py": model} {
				if err := idx.Update(file, []byte(code)); err != nil {
					t.Fatal(err)
				}
			}
			var labels []string
			for _, item := range idx.Complete(uri, src, renamePosition(before)) {
				labels = append(labels, item.Label)
			}
			if !slices.Equal(labels, strings.Fields(tt.want)) {
				t.Fatalf("got %q, want %q", labels, tt.want)
			}
		})
	}
}

func TestPythonColdClassCompletion(t *testing.T) {
	const main = "import unused\nfrom pkg import View as Panel\nview = Panel()\nview.container().co"
	const uri = "file:///demo/main.py"
	files := map[string]string{
		"/demo/pkg/__init__.py": "from .view import View\n",
		"/demo/pkg/view.py":     "from .base import Parent as Ancestor\nclass View(Ancestor): pass\n",
		"/demo/pkg/base.py":     "from .model import Box\nclass Parent:\n    def container(self) -> Box: ...\n",
		"/demo/pkg/model.py":    "class Box:\n    count: int\n",
		"/demo/unused.py":       "class Box:\n    color: str\n",
	}
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	keys := map[string]indexcache.Key{}
	for _, restore := range []bool{false, true} {
		idx := New("/demo")
		idx.SetManifest(func(path string) bool { _, ok := files[path]; return ok })
		if err := idx.Update(uri, []byte(main)); err != nil {
			t.Fatal(err)
		}
		load := func(path string) {
			dep := protocol.FileURI(path)
			if idx.files[path] != nil {
				return
			}
			if path == "/demo/unused.py" {
				t.Fatal("unrelated import loaded")
			}
			if restore {
				if !idx.Restore(dep, cache, keys[path]) {
					t.Fatalf("restore %s", path)
				}
			} else {
				if err := idx.Update(dep, []byte(files[path])); err != nil {
					t.Fatal(err)
				}
				keys[path] = indexcache.Key{byte(len(keys) + 1)}
				idx.Save(dep, cache, keys[path])
			}
		}
		check := func(want string) {
			t.Helper()
			items := idx.CompleteWithImports(uri, main, renamePosition(main), load)
			if len(items) != 1 || items[0].Label != want || idx.FileCount() != 5 {
				t.Fatalf("restore=%t: got %v (%d files), want %s", restore, items, idx.FileCount(), want)
			}
		}
		check("count")
		cache.Flush()
		if err := idx.Update("file:///demo/pkg/model.py", []byte("class Box:\n    code: str\n")); err != nil {
			t.Fatal(err)
		}
		check("code")
	}
}
