package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonReachingAssignments(t *testing.T) {
	const code = `def choose(flag):
    if flag:
        factory = green
        factory(1)
    else:
        factory = blue
        factory(2)
    factory(3)
    factory = factory(4)
    factory(5)
    def other():
        factory = red
        return factory(6)
    return factory(7)
`
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for _, pass := range []string{"cold", "cached"} {
		idx := New("/" + pass)
		uri := "file:///" + pass + "/local.py"
		key := indexcache.Key{21}
		if pass == "cold" {
			if err := idx.Update(uri, []byte(code)); err != nil {
				t.Fatal(err)
			}
			idx.Save(uri, cache, key)
			cache.Flush()
		} else if !idx.Restore(uri, cache, key) {
			t.Fatal("restore")
		}
		at := func(text string) protocol.Position { return pyNavAt(t, code, text, 0) }
		check := func(text string, want ...string) {
			t.Helper()
			pyNavCheck(t, idx.PythonDefinition(uri, at(text), nil), want...)
		}
		check("factory(1)", "local.py:2:8")
		check("factory(2)", "local.py:5:8")
		check("factory(3)", "local.py:2:8", "local.py:5:8")
		check("factory = blue", "local.py:5:8")
		check("factory(4)", "local.py:2:8", "local.py:5:8")
		check("factory(5)", "local.py:8:4")
		check("factory(6)", "local.py:11:8")
		check("factory(7)", "local.py:8:4")
		for _, query := range []string{"factory(2)", "factory(3)", "factory(5)", "factory = blue"} {
			pos := at(query)
			pyNavCheck(t, idx.PythonDeclaration(uri, pos, nil), "local.py:2:8")
			refs := idx.References(t.Context(), uri, pos, false)
			pyNavCheck(t, refs, "local.py:3:8", "local.py:5:8", "local.py:6:8", "local.py:7:4", "local.py:8:4", "local.py:8:14", "local.py:9:4", "local.py:13:11")
			all := idx.References(t.Context(), uri, pos, true)
			if len(all) != len(refs)+1 || !slices.Equal(all[1:], refs) || all[0].Range.Start != at("factory = green") {
				t.Fatalf("references %v", all)
			}
			old, _, sites, err := idx.RenameSites(t.Context(), uri, pos, "maker", func(string) (string, error) { return code, nil })
			if err != nil || old != "factory" || !slices.Equal(sites, all) {
				t.Fatalf("rename %s %v %v", old, sites, err)
			}
		}
	}
}

func TestPythonReachingControlFlow(t *testing.T) {
	const uri = "file:///p/local.py"
	cases := []struct {
		name, code string
		want       []string
	}{
		{"else without value", "def f(a):\n if a:\n  x = left\n else:\n  return x()", nil},
		{"before first write", "def f(a):\n if a:\n  return x()\n else:\n  x = right", nil},
		{"all paths exit", "def f(a):\n if a:\n  x = left\n  return\n else:\n  x = right\n  raise Error\n x()", nil},
		{"no fallthrough", "def f(a):\n if a:\n  x = left\n  return\n x()", nil},
		{"return excludes first", "def f(a):\n if a:\n  x = left\n  return 1\n else:\n  x = right\n x()", []string{"local.py:5:2"}},
		{"raise excludes second", "def f(a):\n if a:\n  x = left\n else:\n  x = right\n  raise Error\n x()", []string{"local.py:2:2"}},
		{"parameter and branch", "def f(a,x):\n if a: x=left\n x()", []string{"local.py:0:8", "local.py:1:7"}},
		{"prior assignment in else", "def f(a):\n x = first\n if a: x = left\n else: x()", []string{"local.py:1:1"}},
		{"elif condition", "def f(a,x):\n if a: x=left\n elif x(): pass\n else: x=right", []string{"local.py:0:8"}},
		{"elif and nested exit", "def f(a,b,c):\n if a:\n  if b: x=p\n  else: return\n elif c:\n  x=q\n else:\n  x=r\n x()", []string{"local.py:2:8", "local.py:5:2", "local.py:7:2"}},
		{"sequential", "def f():\n x=a\n x=b\n x()", []string{"local.py:2:1"}},
		{"right before write", "def f(x):\n x=x()\n return x", []string{"local.py:0:6"}},
		{"nested scope", "def f():\n x=a\n def g():\n  x=b\n  return x()", []string{"local.py:3:2"}},
		{"tabs and comments", "def f(a):\n\tif a:\n\t\tx=p\n\telse:\n\t\t# comment\n\t\tx=q\n\t\tx()", []string{"local.py:5:2"}},
		{"one line", "def f(a):\n    if a: x=p; x()\n    else: x=q", []string{"local.py:1:10"}},
		{"prior plus optional branch", "def f(a):\n x=p\n if a: x=q\n x()", []string{"local.py:1:1", "local.py:2:7"}},
		{"type annotation", "def f(a):\n x: T\n if a: x=p\n else: x=q\n x()", []string{"local.py:2:7", "local.py:3:7"}},
		{"shadowed lambda", "def f(a):\n if a: x=p\n else: x=q\n return lambda x: x()", []string{"local.py:3:15"}},
		{"shadowed comprehension", "def f(a):\n if a: x=p\n else: x=q\n return [x() for x in a]", []string{"local.py:3:17"}},
		{"multiple joins", "def f(a,b,c):\n x=p\n if a: x=q\n if b: x=r\n if c: x=s\n x()", []string{"local.py:1:1", "local.py:2:7", "local.py:3:7", "local.py:4:7"}},
		{"isinstance narrowing", "def f(a):\n if isinstance(a, str):\n  x=p\n else:\n  x=q\n  x()", []string{"local.py:4:2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			idx := New("/p")
			if err := idx.Update(uri, []byte(c.code+"\n")); err != nil {
				t.Fatal(err)
			}
			if idx.files["/p/local.py"].partial || !strings.Contains(c.code, "x()") {
				t.Fatal("invalid sample")
			}
			pyNavCheck(t, idx.PythonDefinition(uri, pyNavAt(t, c.code, "x()", 0), nil), c.want...)
		})
	}
}

func TestPythonReachingBound(t *testing.T) {
	const uri = "file:///p/local.py"
	source := "def f(a):\n x=initial\n" + strings.Repeat(" if a: x=value\n", pyMaxWrites) + " x()\n x=last\n x(1)\n"
	idx := New("/p")
	if err := idx.Update(uri, []byte(source)); err != nil {
		t.Fatal(err)
	}
	pyNavCheck(t, idx.PythonDefinition(uri, pyNavAt(t, source, "x()", 0), nil))
	got := idx.PythonDefinition(uri, pyNavAt(t, source, "x(1)", 0), nil)
	if len(got) != 1 || got[0].Range.Start != pyNavAt(t, source, "x=last", 0) {
		t.Fatalf("overwrite after a large join: %v", got)
	}
}

func TestPythonFunctionLocalProof(t *testing.T) {
	const code = `exported = 0
class Worker:
    field = 0
    def method(self, arg):
        value = 1
        def capture():
            return value
        def shadow(value):
            return value
        return value + arg

def update():
    global exported
    exported = 1
    return exported

def shared():
    token = 1
    def replace():
        nonlocal token
        token = 2
    return token

def other(arg):
    from lib import name
    name = 2
    arg = 3
    for element in []: pass
    return name + arg
`
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	for _, pass := range []string{"cold", "cached"} {
		idx := New("/" + pass)
		path := "/" + pass + "/local.py"
		uri := "file://" + path
		key := indexcache.Key{22}
		if pass == "cold" {
			if err := idx.Update(uri, []byte(code)); err != nil {
				t.Fatal(err)
			}
			idx.Save(uri, cache, key)
			cache.Flush()
		} else if !idx.Restore(uri, cache, key) {
			t.Fatal("restore")
		}
		capture := protocol.Position{Line: 6, Character: 19}
		for _, p := range []protocol.Position{{Line: 4, Character: 8}, capture, {Line: 9, Character: 15}} {
			if !idx.PythonFunctionLocal(path, p) {
				t.Fatalf("%s missing proof %v", pass, p)
			}
			pyNavCheck(t, idx.References(t.Context(), uri, p, true), "local.py:4:8", "local.py:6:19", "local.py:9:15")
		}
		for _, name := range []string{"exported = 0", "Worker", "field = 0", "method", "self", "arg", "shadow(value)", "exported = 1", "token = 1", "token = 2", "name = 2", "arg = 3", "element"} {
			at := pyNavAt(t, code, name, 0)
			if _, ok := idx.files[path].refAt(at); !ok {
				t.Fatalf("no binding under test %s", name)
			}
			if idx.PythonFunctionLocal(path, at) {
				t.Fatalf("%s unproven local %s", pass, name)
			}
		}
		read := func(string) (string, error) { return code, nil }
		_, _, sites, err := idx.RenameSites(t.Context(), uri, capture, "amount", read)
		if err != nil {
			t.Fatal(err)
		}
		pyNavCheck(t, sites, "local.py:4:8", "local.py:6:19", "local.py:9:15")
		if _, _, _, err = idx.RenameSites(t.Context(), uri, capture, "arg", read); err == nil {
			t.Fatal("rename captured a parameter")
		}
	}
}
