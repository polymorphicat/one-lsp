package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonTypeCacheAndRoots(t *testing.T) {
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	const model = "import dataclasses as dc\n@dc.dataclass(slots=True)\nclass Entry:\n    cost: int\n    tag: str\n"
	const main = "import model as m\ndef read(item: None | m.Entry):\n    if item is not None:\n        print(item.cost)\n    if item is None:\n        return 0\n    return item.cost\nline=m.Entry(tag='ok', cost='oops')\n"
	files := []struct{ name, text string }{{"model.py", model}, {"main.py", main}}
	src := New("/old")
	for i, file := range files {
		uri := "file:///old/" + file.name
		if err := src.Update(uri, []byte(file.text)); err != nil {
			t.Fatal(err)
		}
		src.Save(uri, cache, indexcache.Key{byte(i)})
	}
	cache.Flush()
	cold := New("/left", "/right")
	for _, dir := range []string{"left", "right"} {
		for i, file := range files {
			if !cold.Restore("file:///"+dir+"/"+file.name, cache, indexcache.Key{byte(i)}) {
				t.Fatal("could not restore", file.name)
			}
		}
	}
	if err := cold.Update("file:///right/model.py", []byte(strings.Replace(model, "cost: int", "cost: str", 1))); err != nil {
		t.Fatal(err)
	}
	for root, idx := range map[string]*Index{"old": src, "left": cold, "right": cold} {
		uri := "file:///" + root + "/main.py"
		issues := idx.PythonProblems(t.Context(), uri)
		if root == "right" {
			if len(issues) != 0 {
				t.Errorf("changed dependency %+v", issues)
			}
		} else if len(issues) != 1 || issues[0].Code != "reportArgumentType" || issues[0].Range.Start.Line != 7 {
			t.Errorf("%s diagnostics %+v", root, issues)
		}
		for _, p := range []protocol.Position{{Line: 3, Character: 21}, {Line: 6, Character: 17}} {
			got := idx.Definition(uri, p)
			if len(got) != 1 || got[0].URI != "file:///"+root+"/model.py" || got[0].Range.Start.Line != 3 {
				t.Errorf("field at %+v: %+v", p, got)
			}
		}
	}
}

func TestPythonRejectUnsupportedBindings(t *testing.T) {
	const defs = "from dataclasses import dataclass\n@dataclass\nclass Price:\n    amount: int\n"
	const imports = "from model import Price as Value\n"
	tests := []struct {
		name, code string
		errors     []string
	}{
		{"shadowed", "def use(Value):\n    x=Value('bad')\n    return x.unresolved", nil},
		{"rebound", "x=Value(1)\nx=untyped()\nx.unknown", nil},
		{"union", "def use(x: Value | int): return x.unknown", nil},
		{"unresolved_dynamic", "factory=unknown\ny=factory('bad')\nprint(y.unknown)", nil},
		{"unrelated_decorator", "@other\nclass Plain:\n    attr: bool\ny=Plain(7)\ny.not_declared", nil},
		{"inherited", "from dataclasses import dataclass\n@dataclass\nclass Child(Parent):\n    attr: bool\ny=Child(7)\ny.parent", nil},
		{"early_return_not_taken", "def use(x: Value | None):\n    if x is None:\n        print('missing')\n    return x.amount", []string{"reportOptionalMemberAccess"}},
		{"branch_only", "def use(x: Value | None):\n    if x is not None:\n        print(x.amount)\n    return x.amount", []string{"reportOptionalMemberAccess"}},
		{"shadowed_type", "class int: pass\ndef cost(n: int): return n\nprice=cost('x')", nil},
		{"scalar", "def cost(n: int): return n\nprice=cost('x')", []string{"reportArgumentType"}},
		{"numeric_tower", "def cost(n: float): return n\nprice=cost(1)", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			index := New("/demo")
			const uri = "file:///demo/test.py"
			if err := index.Update(uri, []byte(imports+tc.code+"\n")); err != nil {
				t.Fatal(err)
			}
			index.SetManifest(func(path string) bool { return path == "/demo/model.py" || path == "/demo/test.py" })
			index.PythonInputs("/demo/test.py", func(path string) {
				if path != "/demo/model.py" {
					t.Fatal(path)
				}
				if err := index.Update(protocol.FileURI(path), []byte(defs)); err != nil {
					t.Fatal(err)
				}
			})
			var got []string
			for _, d := range index.PythonProblems(t.Context(), uri) {
				got = append(got, d.Code)
			}
			if !slices.Equal(got, tc.errors) {
				t.Fatalf("got %v, wanted %v", got, tc.errors)
			}
		})
	}
}

func TestPythonScalarAnnotationDiagnostics(t *testing.T) {
	const helper = "file:///src/values.py"
	const caller = "file:///src/app.py"
	const defs = `from typing import Optional as Opt, Union
import typing as t
from dataclasses import dataclass
def convert(p: str | None, n: Opt[int], count: t.Union[int, str], active: t.Optional[bool], fmt: Union[bytes, None]):
    pass
@dataclass
class Row:
    index: int | None
    title: str | bytes
`
	const code = `from values import convert, Row
convert(None, None, True, False, b'')
convert("hi", 1, "many", None, None)
convert(42, "wrong", None, 2, "fmt")
Row(title=b'hi', index=None)
Row(2, 3.5)
x: float | None = True
y: complex = 1j
label: str | bytes = 123
def f() -> str | None:
    def inner() -> int:
        return "bad"
    def unchecked():
        return 42
    return 7
def g() -> float:
    return 42
`
	for _, restore := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{helper: defs, caller: code}, restore)
		got := idx.PythonProblems(t.Context(), caller)
		lines := []uint32{3, 3, 3, 3, 3, 5, 8, 11, 14}
		if len(got) != len(lines) {
			t.Fatalf("restore=%v: %+v", restore, got)
		}
		for i, line := range lines {
			code := "reportArgumentType"
			if line == 8 {
				code = "reportAssignmentType"
			}
			if line >= 11 {
				code = "reportReturnType"
			}
			if got[i].Range.Start.Line != line || got[i].Code != code {
				t.Fatalf("wrong diagnostic: %+v", got[i])
			}
		}
		if err := idx.Update(helper, []byte(strings.Replace(defs, "p: str | None", "p: int | str | None", 1))); err != nil {
			t.Fatal(err)
		}
		if got := idx.PythonProblems(t.Context(), caller); len(got) != len(lines)-1 {
			t.Fatalf("stale signature: %+v", got)
		}
	}
}

func TestPythonSkipUnresolvedScalarUnions(t *testing.T) {
	const uri = "file:///src/model.py"
	const code = `from other_module import Optional
class int: pass
def f(a: int | None, b: str | Custom, c: Optional[str], d: list[str]): pass
f("anything", 1, 2, False)
fallback: int | str = b'x'
def unresolved() -> str | Something:
    return 42
`
	idx := namespaceProject(t, map[string]string{uri: code}, true)
	if got := idx.PythonProblems(t.Context(), uri); len(got) != 0 {
		t.Fatalf("unsupported type: %+v", got)
	}
}
