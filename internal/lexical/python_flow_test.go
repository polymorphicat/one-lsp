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
		{"captured after exit", "def f(a,p,q):\n if a:\n  x=p\n  return\n else:\n  x=q\n  def inner(): return x()\n  return inner()", []string{"local.py:5:2"}},
		{"captured after join", "def f(a,p,q):\n if a: x=p\n else: x=q\n def inner(): return x()\n return inner()", []string{"local.py:1:7", "local.py:2:7"}},
		{"lambda capture", "def f(a,p,q):\n if a: x=p\n else: x=q\n return lambda: x()", []string{"local.py:1:7", "local.py:2:7"}},
		{"lambda default capture", "def f(a,p,q):\n if a: x=p\n else: x=q\n return lambda x=x: x()", []string{"local.py:3:15"}},
		{"late lambda call uncertain", "def f(p,q):\n x=p\n read=lambda: x()\n x=q\n return read()", nil},
		{"free in comprehension", "def f(a,p,q):\n if a: x=p\n else:\n  x=q\n  return [x() for i in range(2)]", []string{"local.py:3:2"}},
		{"elif exits", "def f(a,b,c,p,q,r,s):\n if a:\n  x=p\n  return\n elif b:\n  x=q\n  raise ValueError\n elif c: x=r\n else: x=s\n return x()", []string{"local.py:7:9", "local.py:8:7"}},
		{"constant false", "def f(p,q):\n if False: x=p\n else: x=q\n return x()", []string{"local.py:2:7"}},
		{"constant elif true", "def f(p,q):\n if False: x=p\n elif True: x=q\n else: x=p\n return x()", []string{"local.py:2:12"}},
		{"for else arm", "def f(flags,p,q):\n for flag in flags:\n  if flag: x=p\n  else:\n   x=q\n   x()", []string{"local.py:4:3"}},
		{"continue exits iteration", "def f(flags,p,q):\n for flag in flags:\n  if flag:\n   x=p\n   continue\n  x=q\n  x()", []string{"local.py:5:2"}},
		{"break exits iteration", "def f(flags,p,q):\n while flags:\n  if flags.pop():\n   x=p\n   break\n  x=q\n  x()", []string{"local.py:5:2"}},
		{"break skips loop else", "def f(flags,p,q):\n for flag in flags:\n  if flag:\n   x=p\n   break\n else: x=q\n return x()", []string{"local.py:3:3", "local.py:5:7"}},
		{"continue reaches loop else", "def f(flags,p,q):\n x=q\n for flag in flags:\n  x=p\n  continue\n else: return x()", []string{"local.py:1:1", "local.py:3:2"}},
		{"first and later iterations", "def f(items,p,q):\n x=p\n for _ in items:\n  x()\n  x=q", []string{"local.py:1:1", "local.py:4:2"}},
		{"zero and one or more iterations", "def f(items,p,q):\n x=p\n for _ in items:\n  x=q\n return x()", []string{"local.py:1:1", "local.py:3:2"}},
		{"while repeated condition", "def f(p,q):\n x=p\n while x():\n  x=q", []string{"local.py:1:1", "local.py:3:2"}},
		{"while true break", "def f(p,q):\n x=p\n while True:\n  x=q\n  break\n return x()", []string{"local.py:3:2"}},
		{"while false", "def f(p,q):\n x=p\n while False:\n  x=q\n return x()", []string{"local.py:1:1"}},
		{"loop target", "def f(seq,p):\n x=p\n for x in seq:\n  x()", []string{"local.py:2:5"}},
		{"later loop target", "def f(a,p,q):\n if a: x=p\n else:\n  x=q\n  x()\n for x in (p,q): pass", []string{"local.py:3:2"}},
		{"later unsupported write", "def f(a,p,q):\n if a: x=p\n else:\n  x=q\n  x()\n x+=1", []string{"local.py:3:2"}},
		{"with target", "def f(ctx,p):\n x=p\n with ctx as x:\n  x()", []string{"local.py:2:13"}},
		{"with else arm", "def f(ctx,a,p,q):\n with ctx:\n  if a: x=p\n  else:\n   x=q\n   x()", []string{"local.py:4:3"}},
		{"with return exits", "def f(ctx,a,p,q):\n with ctx:\n  if a:\n   x=p\n   return\n  x=q\n return x()", []string{"local.py:5:2"}},
		{"with may suppress raise", "def f(ctx,a,p,q):\n with ctx:\n  if a:\n   x=p\n   raise ValueError\n  x=q\n return x()", []string{"local.py:3:3", "local.py:5:2"}},
		{"returned lambda before sibling", "def f(a,p,q):\n if a:\n  x=p\n  return lambda: x()\n else: x=q", []string{"local.py:2:2"}},
		{"deferred parameter reassignment", "def f(x,q):\n read=lambda: x()\n x=q\n return read()", nil},
		{"deferred generator expression", "def f(p,q):\n x=p\n result=(x() for _ in range(1))\n x=q\n return result", nil},
		{"immediate comprehension", "def f(p,q):\n x=p\n result=[x() for _ in range(1)]\n x=q\n return result", []string{"local.py:1:1"}},
		{"nonlocal read after join", "def f(a,p,q):\n if a: x=p\n else: x=q\n def inner():\n  nonlocal x\n  return x()\n return inner()", []string{"local.py:1:7", "local.py:2:7"}},
		{"nonlocal write invalidates on call", "def f(p,q):\n x=p\n def write():\n  nonlocal x\n  x=q\n write()\n return x()", nil},
		{"nonlocal conditional incoming", "def f(a,p,q):\n x=p\n def write():\n  nonlocal x\n  if a: x=q\n  return x()\n return write()", nil},
		{"nonlocal both branches", "def f(a,p,q):\n x=p\n def write():\n  nonlocal x\n  if a: x=p\n  else: x=q\n  return x()\n return write()", []string{"local.py:4:8", "local.py:5:8"}},
		{"deferred inside loop", "def f(flags,p,q):\n read=None\n for flag in flags:\n  if flag: x=p\n  else:\n   x=q\n   read=lambda: x()\n return read", nil},
		{"captured with target", "def f(ctx,p):\n x=p\n with ctx as x:\n  return lambda: x()", []string{"local.py:2:13"}},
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
func TestPythonRedirectedCells(t *testing.T) {
	const uri = "file:///p/local.py"
	tests := []struct {
		name, code, definition, declaration string
		want                                []string
	}{
		{"nonlocal", "def f(p,q):\n x=p\n def change():\n  nonlocal x\n  x=q\n  return x()\n return change()\n", "local.py:4:2", "local.py:1:1", []string{"local.py:1:1", "local.py:3:11", "local.py:4:2", "local.py:5:9"}},
		{"later declaration", "def f(p,q):\n def change():\n  nonlocal x\n  x=q\n  return x()\n x=p\n return change()\n", "local.py:3:2", "local.py:5:1", []string{"local.py:2:11", "local.py:3:2", "local.py:4:9", "local.py:5:1"}},
		{"nearest cell", "def f(p,q):\n x=p\n def mid():\n  x=q\n  def read():\n   nonlocal x\n   return x()\n  return read()\n return mid()\n", "local.py:3:2", "local.py:3:2", []string{"local.py:3:2", "local.py:5:12", "local.py:6:10"}},
		{"nested global bypasses local", "x=int\ndef f(p,q):\n x=p\n def change():\n  global x\n  x=q\n  return x()\n return change()\n", "local.py:5:2", "local.py:0:0", []string{"local.py:0:0", "local.py:4:9", "local.py:5:2", "local.py:6:9"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idx := New("/p")
			if err := idx.Update(uri, []byte(tc.code)); err != nil {
				t.Fatal(err)
			}
			pos := pyNavAt(t, tc.code, "x()", 0)
			pyNavCheck(t, idx.PythonDefinition(uri, pos, nil), tc.definition)
			pyNavCheck(t, idx.PythonDeclaration(uri, pos, nil), tc.declaration)
			pyNavCheck(t, idx.References(t.Context(), uri, pos, true), tc.want...)
			if idx.PythonFunctionLocal("/p/local.py", pos) {
				t.Fatal("redirected cell admitted as local")
			}
			read := func(string) (string, error) { return tc.code, nil }
			_, _, sites, err := idx.RenameSites(t.Context(), uri, pos, "maker", read)
			if err != nil {
				t.Fatal(err)
			}
			pyNavCheck(t, sites, tc.want...)
		})
	}
}

func TestPythonRedirectedImports(t *testing.T) {
	const dep = "file:///p/dep.py"
	const source = "def x(): return 1\n"
	cases := []struct{ name, code, want string }{
		{"global write", "from dep import x\ndef f(q):\n global x\n x=q\n return x()\n", "local.py:3:1"},
		{"nonlocal write", "def f(q):\n from dep import x\n def change():\n  nonlocal x\n  x=q\n  return x()\n return change()\n", "local.py:4:2"},
		{"read only global", "from dep import x\ndef f():\n global x\n return x()\n", "dep.py:0:4"},
		{"read only nonlocal", "def f():\n from dep import x\n def read():\n  nonlocal x\n  return x()\n return read()\n", "dep.py:0:4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const uri = "file:///p/local.py"
			idx := New("/p")
			for path, text := range map[string]string{uri: tc.code, dep: source} {
				if err := idx.Update(path, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			pos := pyNavAt(t, tc.code, "x()", 0)
			pyNavCheck(t, idx.PythonDefinition(uri, pos, nil), tc.want)
			if strings.HasPrefix(tc.want, "dep.py:") {
				pyNavCheck(t, idx.PythonDeclaration(uri, pos, nil), tc.want)
				return
			}
			pyNavCheck(t, idx.PythonDeclaration(uri, pos, nil))
			pyNavCheck(t, idx.References(t.Context(), uri, pos, true))
			read := func(path string) (string, error) {
				if path == dep {
					return source, nil
				}
				return tc.code, nil
			}
			if _, _, _, err := idx.RenameSites(t.Context(), uri, pos, "renamed", read); err == nil {
				t.Fatal("renaming a redirected import would edit the exporting module")
			}
		})
	}
}
