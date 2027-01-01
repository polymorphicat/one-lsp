package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestPythonConditionalReexport(t *testing.T) {
	const caller = `from shim import parse as read
import shim
read("x")
shim.parse("x")
`
	const shim = `try:
    from preferred import parse
except ImportError:
    from legacy import parse
`
	const bind = `try:
    import preferred
    parse = preferred.parse
except ImportError:
    from legacy import parse
`
	const impl = "def parse(value): pass\n"
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	source := New("/old")
	fresh := New("/new")
	for i, f := range []struct{ name, src string }{{"main.py", caller}, {"preferred.py", impl}, {"shim.py", shim}, {"legacy.py", impl}} {
		old := "file:///old/" + f.name
		if err := source.Update(old, []byte(f.src)); err != nil {
			t.Fatal(err)
		}
		key := indexcache.Key{byte(i + 1)}
		source.Save(old, cache, key)
		cache.Flush()
		if !fresh.Restore("file:///new/"+f.name, cache, key) {
			t.Fatal("failed to restore", f.name)
		}
	}
	for root, idx := range map[string]*Index{"file:///old/": source, "file:///new/": fresh} {
		uri := root + "main.py"
		change := func(file, text string) {
			t.Helper()
			if err := idx.Update(root+file, []byte(text)); err != nil {
				t.Fatal(err)
			}
		}
		expect := func(want ...string) {
			t.Helper()
			for _, probe := range []string{"parse as", "read(", "parse("} {
				at := pyNavAt(t, caller, probe, 0)
				pyNavCheck(t, idx.PythonDefinition(uri, at, nil), want...)
			}
		}
		expect("preferred.py:0:4", "legacy.py:0:4")
		// An edit cannot safely pick one of the two possible bindings.
		pyNavCheck(t, idx.Definition(uri, pyNavAt(t, caller, "read(", 0)))
		change("shim.py", bind)
		expect("shim.py:2:4", "legacy.py:0:4")
		change("legacy.py", "def unrelated(): pass\n")
		expect("shim.py:2:4")
		change("shim.py", shim)
		expect("preferred.py:0:4")
		change("preferred.py", "def unrelated(): pass\n")
		expect()
		change("legacy.py", impl)
		expect("legacy.py:0:4")
		change("preferred.py", impl)
		change("shim.py", strings.Replace(shim, "from legacy", "from preferred", 1))
		expect("preferred.py:0:4")
		change("shim.py", shim+"from final import parse\n")
		expect()
		change("shim.py", "from preferred import parse\nfrom legacy import parse\n")
		expect("legacy.py:0:4")
	}
}
