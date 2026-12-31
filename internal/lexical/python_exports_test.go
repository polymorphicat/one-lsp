package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonComposedExports(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const (
		catalog = `__all__ = ["open_item"]
def open_item(): pass
def open_other(): pass
`
		core = `from .catalog import *
from .catalog import __all__ as items
from .filters import *
from . import filters
from .lookup import find as search
__all__ = (items + filters.__all__)
__all__ += [
    "search",  # keep the alias
]
`
		main = `import kit
kit.open_item()
kit.open_other()
kit.match()
kit.search()
print("open_item")
`
	)
	files := []struct{ name, source string }{
		{"kit/core/catalog.py", catalog},
		{"kit/core/filters.py", "__all__ = ['match']\ndef match(): pass\ndef open_item(): pass\n"},
		{"kit/core/lookup.py", "def find(): pass\n"},
		{"kit/core/__init__.py", core},
		{"kit/__init__.py", "from .core import *\n"},
		{"main.py", main},
		{"other.py", "def open_item(): pass\nopen_item()\n"},
	}
	for _, run := range []string{"cold", "restored"} {
		idx := New("/" + run)
		root := "file:///" + run + "/"
		for i, f := range files {
			uri, key := root+f.name, indexcache.Key{byte(i + 1)}
			if run == "cold" {
				if err := idx.Update(uri, []byte(f.source)); err != nil {
					t.Fatal(err)
				}
				idx.Save(uri, cache, key)
			} else if !idx.Restore(uri, cache, key) {
				t.Fatal("restore", f.name)
			}
		}
		cache.Flush()
		check := func(file int, line, col uint32, target int, row uint32) {
			t.Helper()
			hits := idx.Definition(root+files[file].name, protocol.Position{Line: line, Character: col})
			if target < 0 {
				if len(hits) != 0 {
					t.Errorf("%s %s:%d: unexpected %v", run, files[file].name, line, hits)
				}
				return
			}
			if len(hits) != 1 || hits[0].URI != root+files[target].name || hits[0].Range.Start.Line != row {
				t.Errorf("%s %s:%d: wanted %s:%d, got %v", run, files[file].name, line, files[target].name, row, hits)
			}
		}
		check(0, 0, 12, 0, 1)
		check(3, 7, 5, 2, 0)
		check(5, 1, 4, 0, 1)
		check(5, 2, 4, -1, 0)
		check(5, 3, 4, 1, 1)
		check(5, 4, 4, 2, 0)
		check(5, 5, 8, -1, 0)

		api, caller := root+files[0].name, root+"main.py"
		pos := protocol.Position{Line: 1, Character: 4}
		refs := idx.References(t.Context(), api, pos, false)
		if len(refs) != 2 || refs[0].URI != api || refs[0].Range.Start.Character != 12 || refs[0].Range.End.Character != 21 || refs[1].URI != caller {
			t.Errorf("%s references %v", run, refs)
		}
		checkComplete := func(want string) {
			t.Helper()
			src := "import kit\nkit.open_"
			got := idx.Complete(caller, src, renamePosition(src))
			if len(got) != 1 || got[0].Label != want {
				t.Errorf("%s completions %v, want %s", run, got, want)
			}
		}
		checkComplete("open_item")
		for _, export := range []string{"open_other", "open_item"} {
			edited := strings.Replace(catalog, "open_item", export, 1)
			if err := idx.Update(api, []byte(edited)); err != nil {
				t.Fatal(err)
			}
			checkComplete(export)
			if export == "open_other" {
				check(5, 1, 4, -1, 0)
				check(5, 2, 4, 0, 2)
				if refs := idx.References(t.Context(), api, pos, false); len(refs) != 0 {
					t.Errorf("%s stale references %v", run, refs)
				}
			} else {
				check(5, 1, 4, 0, 1)
				if got := idx.References(t.Context(), api, pos, false); !slices.Equal(refs, got) {
					t.Errorf("%s references after undo %v", run, got)
				}
			}
		}
	}
}

func TestPythonRejectUnknownExportLists(t *testing.T) {
	for _, list := range []string{
		"__all__ = names()",
		"__all__ = []\n__all__ += names()",
		"__all__ = ['read', dynamic()]",
		"__all__ = ['read'] * 2",
		"__all__ = ['read'] + unknown",
		"from unrelated import others as names\n__all__ = names",
		"from loop import __all__ as names\n__all__ = names",
	} {
		idx := New("/demo")
		for file, code := range map[string]string{
			"main.py":      "from api import *\nread()\n",
			"api.py":       "def read(): pass\n" + list + "\n",
			"unrelated.py": "others = ['read']\n",
			"loop.py":      "from api import __all__ as names\n__all__ = names\n",
		} {
			if err := idx.Update("file:///demo/"+file, []byte(code)); err != nil {
				t.Fatal(err)
			}
		}
		if hits := idx.Definition("file:///demo/main.py", protocol.Position{Line: 1}); len(hits) != 0 {
			t.Errorf("%s: unexpected %v", list, hits)
		}
	}
}

func TestPythonImportedExportList(t *testing.T) {
	idx := New("/demo")
	for file, code := range map[string]string{
		"main.py":   "from facade import *\nrun()\nhidden()\nmore()\n",
		"base.py":   "__all__ = ['run']\ndef run(): pass\ndef hidden(): pass\n",
		"facade.py": "from base import __all__, run, hidden\ndef more(): pass\n__all__ += ['more']\n",
	} {
		if err := idx.Update("file:///demo/"+file, []byte(code)); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"base.py", "", "facade.py"} {
		got := idx.Definition("file:///demo/main.py", protocol.Position{Line: uint32(i + 1)})
		if want == "" && len(got) == 0 {
			continue
		}
		if len(got) != 1 || got[0].URI != "file:///demo/"+want {
			t.Errorf("line %d: wanted %s, got %v", i+1, want, got)
		}
	}
}

func TestPythonWildcardBindingsAndRelativeReexports(t *testing.T) {
	const api = `__all__ = ["Endpoint", "default", "dispatch"]
class Endpoint:
    def invoke(self): pass
default = Endpoint()
def dispatch(): pass
`
	const main = `from api import *
from facade import dispatch as trigger
from pkg import dispatch as nested
Endpoint.invoke(default)
default.invoke()
def submit(v: Endpoint): v.invoke()
trigger()
nested()
def shadow(default): default.invoke()
`
	const first = "from api import dispatch\n"
	const second = "from plugin import *\n"
	const probe = "def run(): dispatch()\n"
	const plugin = "__all__ = ['dispatch']\ndef dispatch(): pass\n"
	const root = "file:///demo/"
	idx := New("/demo")
	update := func(file, source string) {
		t.Helper()
		if err := idx.Update(root+file, []byte(source)); err != nil {
			t.Fatal(err)
		}
	}
	for file, src := range map[string]string{
		"api.py": api, "plugin.py": plugin, "main.py": main,
		"facade.py":            first + second + probe,
		"pkg/__init__.py":      "from .core import dispatch\n",
		"pkg/core/__init__.py": "from .core import dispatch\n",
		"pkg/core/core.py":     "def dispatch(): pass\n",
	} {
		update(file, src)
	}
	check := func(file string, line, col uint32, target string, row uint32) {
		t.Helper()
		hits := idx.Definition(root+file, protocol.Position{Line: line, Character: col})
		if target == "" && len(hits) == 0 {
			return
		}
		if len(hits) != 1 || hits[0].URI != root+target || hits[0].Range.Start.Line != row {
			t.Errorf("%s:%d:%d: want %s:%d, got %v", file, line, col, target, row, hits)
		}
	}
	check("main.py", 3, 9, "api.py", 2)
	check("main.py", 4, 8, "api.py", 2)
	check("main.py", 5, 27, "api.py", 2)
	check("main.py", 7, 0, "pkg/core/core.py", 0)
	check("main.py", 8, 29, "", 0)
	if refs := idx.References(t.Context(), root+"api.py", protocol.Position{Line: 2, Character: 8}, false); len(refs) != 3 {
		t.Errorf("wanted three bound and unbound invocations, got %v", refs)
	}
	for _, tt := range []struct {
		imports, public, target string
		line                    uint32
	}{
		{first + second, plugin, "plugin.py", 1},
		{first + second, strings.Replace(plugin, "['dispatch']", "[]", 1), "api.py", 4},
		{second + first, plugin, "api.py", 4},
	} {
		update("facade.py", tt.imports+probe)
		update("plugin.py", tt.public)
		check("main.py", 6, 0, tt.target, tt.line)
		check("facade.py", 2, 11, tt.target, tt.line)
	}
	update("facade.py", first+"dispatch()\n__all__ = ['dispatch']\n"+second+"dispatch()\n")
	check("facade.py", 1, 0, "api.py", 4)
	check("facade.py", 2, 12, "plugin.py", 1)
	check("facade.py", 4, 0, "plugin.py", 1)
	update("facade.py", "from api import *\ndispatch()\n"+second+"dispatch()\n")
	check("facade.py", 1, 0, "api.py", 4)
	check("facade.py", 3, 0, "plugin.py", 1)
}
