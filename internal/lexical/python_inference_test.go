package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPythonInstancePaths(t *testing.T) {
	const plugin = `from importlib import import_module
from api import Worker
from another import Other
def load(path):
    """Load a plugin and return its instance."""
    module = import_module(path)
    return module.Plugin()
def start(x, y, path):
    if isinstance(x, Worker):
        tool = x
    else:
        if isinstance(y, Worker):
            tool = y
        else:
            tool = load(path)
    tool.§send('unknown', 'ok')
`
	const helper = `from api import Worker
from another import Other
class Client:
    def __init__(self):
        self.prepare()
    def prepare(self):
        self.worker = (Worker() if active else None)
Client().worker.§send(1, 'ok')
`
	const clone = `from api import Worker
class Client:
    def __init__(self, worker=None):
        self._worker = worker or Worker()
    @property
    def worker(self):
        return self._worker
    def clone(self):
        c = self.__class__()
        return c
    def use(self, flag):
        if flag:
            c = self.clone()
        c = self.clone()
        c.worker.§send(1, 'ok')
`
	const inherit = `from api import Worker
import copy
class Parent:
    def clone(self):
        return copy.copy(self)
class Client(Parent, Worker):
    def clone(self):
        c = super().clone()
        return c
    def use(self):
        c = self.clone()
        c.§send(1, 'ok')
`
	const mro = `from api import Worker
class Left(Worker): pass
class Right(Worker):
    def send(self, count: int, label: str): pass
class Child(Left, Right): pass
Child().§send(1, 'ok')
`
	const guard = `from api import Worker
def maybe(x, flag):
    if isinstance(x, Worker) and flag:
        x.§send(3, 'ok')
`
	const fieldGuard = `class Handler:
    def maybe(self, flag):
        from api import Worker
        if isinstance(self.current, Worker) and flag:
            self.current.§send(1, "ok")
`
	const explicit = `from api import Worker
import copy
class Client(Worker):
    def send(self, count, label):
        clone = copy.copy(self)
        return super(Client, clone).§send(count, label)
`
	const later = `from api import Worker
def start():
    current = Client()
    current.§send(1, 'ok')
class Client(Worker): pass
`
	const factory = `from api import Worker
def start():
    Derived = type("Derived", (Worker,), {})
    Derived().§send(1, 'ok')
`
	const setup = `from api import Worker
from check import Base as Case
class Client(Case):
    def setUp(self):
        self.worker = Worker()
    def test_delivery(self):
        self.worker.§send(1, 'ok')
`
	const send = "api.py"
	for _, tt := range []struct {
		name, src, want, shadow string
	}{
		{"dotted import", "import lib.api\nlib.api.Worker().§send(1, 'ok')", send, ""},
		{"dotted annotation", "import lib.api\ndef use(w: lib.api.Worker): w.§send(1, 'ok')", send, ""},
		{"dotted assignment", "import lib.api\nw=lib.api.Worker()\nw.§send(1, 'ok')", send, ""},
		{"dotted module shadowed", "import lib.api\ndef use(lib): lib.api.Worker().§send(1, 'ok')", "", ""},
		{"dotted module missing", "import lib.api2\nlib.api2.Worker().§send(1, 'ok')", "", ""},
		{"inconsistent bases", strings.Replace(mro, "(Left, Right)", "(Worker, Right)", 1), "", ""},
		{"instance check", guard, send, ""},
		{"field check", fieldGuard, send, ""},
		{"field guard different name", strings.Replace(fieldGuard, "self.current.§", "self.other.§", 1), "", ""},
		{"field reassigned", strings.Replace(fieldGuard, "self.current.§", "self.current = unknown\n            self.current.§", 1), "", ""},
		{"field owner reassigned", strings.Replace(fieldGuard, "self.current.§", "self = unknown\n            self.current.§", 1), "", ""},
		{"field outside guard", strings.Replace(fieldGuard, "            self.current.§", "            pass\n        self.current.§", 1), "", ""},
		{"field guard disjunction", strings.Replace(fieldGuard, "and flag", "or flag", 1), "", ""},
		{"disjunction", strings.Replace(guard, "and", "or", 1), "", ""},
		{"shadowed builtin", strings.Replace(guard, "x, flag", "x, flag, isinstance", 1), "", ""},
		{"reassigned", strings.Replace(guard, "x.§", "x = unknown\n        x.§", 1), "", ""},
		{"outside guard", strings.Replace(guard, "        x.§", "        pass\n    x.§", 1), "", ""},
		{"guard and dynamic alternative", plugin, send, ""},
		{"different known classes", strings.Replace(plugin, "(y, Worker)", "(y, Other)", 1), "", ""},
		{"local loader module", plugin, "", "importlib.py"},
		{"unrelated loader", strings.Replace(plugin, "importlib", "another", 1), "", ""},
		{"only dynamic", strings.Replace(plugin, "tool.§", "load(path).§", 1), "", ""},
		{"static module name", strings.Replace(plugin, "import_module(path)", "import_module('another')", 1), "", ""},
		{"literal loader argument", strings.Replace(plugin, "tool = load(path)", "tool = load('another')", 1), "", ""},
		{"reassigned loader", strings.Replace(plugin, "def start", "load = Other\ndef start", 1), "", ""},
		{"known alternative", strings.Replace(plugin, "tool = load(path)", "tool = Other()", 1), "", ""},
		{"only after reassign", strings.Replace(plugin, "tool.§", "tool = load(path)\n    tool.§", 1), "", ""},
		{"multiple exits", strings.Replace(plugin, "module = ", "if path: return Other()\n    module = ", 1), "", ""},
		{"generator", strings.Replace(plugin, "module = ", "yield Other()\n    module = ", 1), "", ""},
		{"delegated initialization", helper, send, ""},
		{"unused initializer", strings.Replace(helper, "self.prepare()", "pass", 1), "", ""},
		{"two concrete fields", strings.Replace(helper, "else None", "else Other()", 1), "", ""},
		{"property of clone", clone, send, ""},
		{"changed alias", strings.Replace(clone, "            c = self.clone()", "            c = other", 1), "", ""},
		{"inherited copy", inherit, send, ""},
		{"shadowed copy", inherit, "", "copy.py"},
		{"diamond", mro, "main.py", ""},
		{"module instance", "import lib.api\nlib.api.active.§send(1, 'ok')", send, ""},
		{"aliased instance", "from lib import api as tasks\ntasks.default.§send(1, 'ok')", send, ""},
		{"module instance shadowed", "from lib import api\ndef use(api): api.active.§send(1, 'ok')", "", ""},
		{"explicit super", explicit, send, ""},
		{"explicit self", strings.Replace(explicit, "Client, clone", "Client, self", 1), send, ""},
		{"super wrong class", strings.Replace(explicit, "Client, clone", "Worker, clone", 1), "", ""},
		{"super wrong receiver", strings.Replace(explicit, "copy.copy(self)", "Worker()", 1), "", ""},
		{"super unverified clone", explicit, "", "copy.py"},
		{"super shadowed", strings.Replace(explicit, "self, count", "self, super, count", 1), "", ""},
		{"super class shadowed", strings.Replace(explicit, "self, count", "self, Client, count", 1), "", ""},
		{"later class", later, send, ""},
		{"later import", strings.Replace(later, "class Client(Worker): pass", "from api import Worker as Client", 1), send, ""},
		{"later local", strings.Replace(later, "class Client", "    Client = unknown\nclass Client", 1), "", ""},
		{"parameter shadows later class", strings.Replace(later, "start()", "start(Client)", 1), "", ""},
		{"empty subclass", factory, send, ""},
		{"subclass with override", strings.Replace(factory, "{}", "{'send': callback}", 1), "", ""},
		{"custom factory", strings.Replace(factory, "start()", "start(type)", 1), "", ""},
		{"unknown base", strings.Replace(factory, "(Worker,)", "(Unknown,)", 1), "", ""},
		{"unittest setup", setup, send, ""},
		{"unittest shadowed", setup, "", "unittest.py"},
		{"unrelated setup", strings.Replace(setup, "Client(Case)", "Client(Worker)", 1), "", ""},
		{"decorated setup", strings.Replace(setup, "def setUp", "@staticmethod\n    def setUp", 1), "", ""},
		{"setup with arguments", strings.Replace(setup, "setUp(self)", "setUp(self, arg)", 1), "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before, after, found := strings.Cut(tt.src, "§")
			if !found {
				t.Fatal("missing cursor marker")
			}
			files := map[string]string{
				"main.py": before + after, "api.py": pyBase, "lib/api.py": "from api import Worker\nactive = Worker()\ndefault = active\n",
				"check.py":   "import unittest as checks\nclass Base(checks.TestCase): pass\n",
				"another.py": "class Other:\n    def send(self, count, label): pass\nPlugin = Other\n",
			}
			if tt.shadow != "" {
				files[tt.shadow] = "def import_module(path): pass\ndef copy(obj): pass\n"
			}
			idx := New("/demo")
			for name, text := range files {
				if err := idx.Update("file:///demo/"+name, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			const main = "file:///demo/main.py"
			hits := idx.Definition(main, renamePosition(before))
			if tt.want == "" {
				if len(hits) > 0 {
					t.Fatalf("unexpected target %v", hits)
				}
				return
			}
			prefix, _, _ := strings.Cut(files[tt.want], "send(")
			if len(hits) != 1 || hits[0].URI != "file:///demo/"+tt.want || protocol.Compare(hits[0].Range.Start, renamePosition(prefix)) != 0 {
				t.Fatalf("expected send on %s, got %v", tt.want, hits)
			}
			if problems := idx.PythonProblems(t.Context(), main); len(problems) != 0 {
				t.Errorf("unexpected diagnostics %v", problems)
			}
		})
	}
}
