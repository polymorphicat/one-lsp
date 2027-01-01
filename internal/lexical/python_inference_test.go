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
	const walrus = `def find(obj):
    from api import Worker
    if isinstance(current := obj.worker, Worker):
        current.§send(1, 'ok')
`
	const byMixin = `from api import Worker
class Hook:
    def send(self, count, label): pass
class Client(Hook, Worker):
    def use(self):
        return super(Hook, self).§send(1, 'ok')
`
	const field = `class Client:
    def __init__(self):
        from lib.api import active as manager
        self.manager = manager
    def use(self):
        self.manager.§send(1, 'ok')
`
	const preset = `from api import Worker
class Client:
    handler = Worker
    def use(self):
        self.handler.§send(self, 1, 'ok')
`
	const indirect = `from lib import api
class Client:
    provider = api.Preferred
    def use(self):
        client = self.provider()
        client.§send(1, 'ok')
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
	const contexts = `from api import Worker
from another import Other
class Resource:
    def acquire(self):
        return self
    def __enter__(self):
        return Worker()
    def __exit__(self, *args):
        pass
def run():
    source = Resource()
    with source.acquire() as target:
        target.§send(1, 'ok')
    with source.acquire() as target:
        pass
`
	const prop = `from api import Worker
from another import Other
class Route:
    def __init__(self):
        self.first = Worker()
        self.last = Worker()
    @property
    def target(self):
        return self.first if ready else self.last
Route().target.§send(1, 'ok')
`
	const repeated = `from lib import api as tasks
from another import Other
def use():
    tool = tasks.Worker()
    tool = tasks.Worker()
    tool = tasks.Worker()
    tool.§send(1, 'ok')
`
	const inner = `from api import Worker
class Collection:
    class Task(Worker): pass
Collection.Task().§send(1, 'ok')
`
	const send = "api.py"
	for _, tt := range []struct {
		name, src, want, shadow string
	}{
		{"context return", contexts, send, ""},
		{"context returns different object", strings.Replace(contexts, "return Worker()", "return Other()", 1), "another.py", ""},
		{"context no enter", strings.Replace(contexts, "__enter__", "other", 1), "", ""},
		{"context unknown return", strings.Replace(contexts, "return Worker()", "return missing()", 1), "", ""},
		{"conditional return", prop, send, ""},
		{"conditional return conflict", strings.Replace(prop, "self.last = Worker()", "self.last = Other()", 1), "", ""},
		{"conditional return unknown", strings.Replace(prop, "else self.last", "else unknown", 1), "", ""},
		{"nested constructor", inner, send, ""},
		{"nested unknown", strings.Replace(inner, "Task(Worker)", "Task(Other)", 1), "", ""},
		{"matching constructors", repeated, send, ""},
		{"mixed constructors", strings.Replace(repeated, "tool = tasks.Worker()", "tool = Other()", 1), "", ""},
		{"guarded previous value", strings.Replace(guard, "x.§", "x = x.§", 1), send, ""},
		{"guarded field alias", strings.Replace(fieldGuard, "self.current.§", "alias = self.current\n            alias.§", 1), send, ""},
		{"dotted import", "import lib.api\nlib.api.Worker().§send(1, 'ok')", send, ""},
		{"dotted annotation", "import lib.api\ndef use(w: lib.api.Worker): w.§send(1, 'ok')", send, ""},
		{"dotted assignment", "import lib.api\nw=lib.api.Worker()\nw.§send(1, 'ok')", send, ""},
		{"dotted module shadowed", "import lib.api\ndef use(lib): lib.api.Worker().§send(1, 'ok')", "", ""},
		{"dotted module missing", "import lib.api2\nlib.api2.Worker().§send(1, 'ok')", "", ""},
		{"inconsistent bases", strings.Replace(mro, "(Left, Right)", "(Worker, Right)", 1), "", ""},
		{"assignment within guard", walrus, send, ""},
		{"no guard leak", strings.Replace(walrus, "        current.", "        pass\n    current.", 1), "", ""},
		{"reassigned bound name", strings.Replace(walrus, "current.§", "current = unknown\n        current.§", 1), "", ""},
		{"bound guard shadowed", strings.Replace(walrus, "find(obj)", "find(obj, isinstance)", 1), "", ""},
		{"bound guard disjunction", strings.Replace(walrus, "Worker):", "Worker) or flag:", 1), "", ""},
		{"super after mixin", byMixin, send, ""},
		{"super start outside MRO", strings.Replace(byMixin, "Client(Hook, Worker)", "Client(Worker)", 1), "", ""},
		{"super start shadowed", strings.Replace(byMixin, "use(self)", "use(self, Hook)", 1), "", ""},
		{"super skips last class", strings.Replace(byMixin, "Client(Hook, Worker)", "Client(Worker, Hook)", 1), "", ""},
		{"super invalid receiver", strings.Replace(byMixin, "super(Hook, self)", "super(Hook, unknown)", 1), "", ""},
		{"imported instance stored in init", field, send, ""},
		{"missing constructor import", strings.Replace(field, "active as", "gone as", 1), "", ""},
		{"shadowed constructor import", strings.Replace(field, "self.manager = manager", "manager = unknown\n        self.manager = manager", 1), "", ""},
		{"constructor changed field", strings.Replace(field, "self.manager = manager", "self.manager = manager\n        self.manager = unknown", 1), "", ""},
		{"class attribute alias", preset, send, ""},
		{"class attribute unknown", strings.Replace(preset, "handler = Worker", "handler = unknown", 1), "", ""},
		{"overridden class attribute", strings.Replace(preset, "    def use", "    def __init__(self, handler): self.handler = handler\n    def use", 1), "", ""},
		{"imported class attribute factory", indirect, send, ""},
		{"missing class attribute", strings.Replace(indirect, "api.Preferred", "api.NoSuchType", 1), "", ""},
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
				"main.py": before + after, "api.py": pyBase, "lib/api.py": "from api import Worker\nactive = Worker()\ndefault = active\nPreferred = Worker\n",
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

func TestPythonImportReboundToWrapper(t *testing.T) {
	idx := New("/project")
	const caller = "file:///project/main.py"
	const api = "file:///project/api.py"
	const code = "from api import send\nfrom functools import partial\nsend = partial(send, 1)\nsend('text')\n"
	if err := idx.Update(api, []byte("def send(count: int, text: str): pass\n")); err != nil {
		t.Fatal(err)
	}
	if err := idx.Update(caller, []byte(code)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at   protocol.Position
		uri  string
		want protocol.Position
	}{
		{protocol.Position{Line: 2, Character: 15}, api, protocol.Position{Character: 4}},
		{protocol.Position{Line: 3}, caller, protocol.Position{Line: 2}},
	} {
		hits := idx.Definition(caller, tc.at)
		if len(hits) != 1 || hits[0].URI != tc.uri || hits[0].Range.Start != tc.want {
			t.Errorf("at %v got %v", tc.at, hits)
		}
		refs := idx.References(t.Context(), tc.uri, tc.want, false)
		if len(refs) == 0 || refs[len(refs)-1].Range.Start != tc.at {
			t.Errorf("references at %v got %v", tc.want, refs)
		}
	}
	if got := idx.PythonProblems(t.Context(), caller); len(got) != 0 {
		t.Fatalf("checked partially applied arguments against the original signature: %v", got)
	}
}
