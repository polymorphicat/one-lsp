package lexical

import (
	"strings"
	"testing"
)

func TestPHPDispatchChains(t *testing.T) {
	const entry = "file:///src/App.php"
	const library = "file:///src/Service.php"
	const types = "file:///src/Records.php"
	const code = `<?php declare(strict_types=1);
namespace Demo;
use Library\{Base as Provider, Item};
class App extends Provider {
    public function check(?Provider $p, Item $item) {
        parent::write(1);
        $this->write(2);
        echo '👋'; $p?->get()?->write("bad");
        $this->item->write(3);
        Provider::open()->item->write(4);
        (new Provider())->get()->write(5);
        self::check($p, $item);
        $p->write("protected");
        Provider::write("instance");
        $p->secret()->write("hidden");
        parent::secret();
        $p->missing()->write("unknown");
        $item->other();
        write("global");
    }
    public static function invalid() {
        $this->write("static");
        parent::write("no-this");
    }
}`
	const base = `<?php namespace Library;
trait Provides { public function get(): ?Item {} }
class Base {
    use Provides;
    public function __construct(public Item $item) {}
    public static function open(): static {}
    protected function write(int $count) {}
    private function secret(): Item {}
}`
	const records = `<?php namespace Library;
class Item { public function write(int $count) {} }`
	files := map[string]string{
		entry: code, library: base, types: records,
		"file:///src/Unrelated.php": `<?php namespace Demo; class Item { public function other() {} public function write(int $count) {} }`,
		"file:///other/Records.php": records,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		check := func(needle, target, declaration string) {
			t.Helper()
			at := renamePosition(code[:strings.Index(code, needle)])
			got := idx.Definition(entry, at)
			if target == "" {
				if len(got) > 0 {
					t.Errorf("cached=%v unexpected %s: %v", cached, needle, got)
				}
				return
			}
			want := renamePosition(files[target][:strings.Index(files[target], declaration)])
			if len(got) != 1 || got[0].URI != target || got[0].Range.Start != want {
				t.Errorf("cached=%v %s: got %v, want %s %v", cached, needle, got, target, want)
			}
		}
		for _, needle := range []string{"write(1)", "write(2)"} {
			check(needle, library, "write(int")
		}
		for _, needle := range []string{`write("bad")`, "write(3)", "write(4)", "write(5)"} {
			check(needle, types, "write(int")
		}
		check("get()?", library, "get():")
		check("open()->", library, "open():")
		check("check($p", entry, "check(?")
		for _, needle := range []string{`write("protected")`, `write("instance")`, "secret()->", "secret();", `write("hidden")`, `write("unknown")`, "other();", `write("global")`, `write("static")`, `write("no-this")`} {
			check(needle, "", "")
		}
		at := renamePosition(records[:strings.Index(records, "write(")])
		if refs := idx.References(t.Context(), types, at, false); len(refs) != 4 {
			t.Errorf("references: %v", refs)
		}
		want := renamePosition(code[:strings.Index(code, `"bad"`)])
		if got := idx.PHPTypeProblems(t.Context(), entry); len(got) != 1 || got[0].Range.Start != want {
			t.Errorf("strict diagnostics: %v", got)
		}
		for _, change := range []struct{ uri, src string }{{types, `<?php namespace Library; class Item {}`}, {library, `<?php namespace Library; class Base {}`}, {"file:///src/Duplicate.php", records}} {
			if err := idx.Update(change.uri, []byte(change.src)); err != nil {
				t.Fatal(err)
			}
			check(`write("bad")`, "", "")
			if got := idx.PHPTypeProblems(t.Context(), entry); len(got) != 0 {
				t.Errorf("stale diagnostics: %v", got)
			}
			idx.Remove(change.uri)
			if src := files[change.uri]; src != "" {
				if err := idx.Update(change.uri, []byte(src)); err != nil {
					t.Fatal(err)
				}
			}
			check(`write("bad")`, types, "write(int")
		}
	}
}

func TestPHPScopeAndVisibility(t *testing.T) {
	const entry = "file:///src/Client.php"
	const api = "file:///src/Api.php"
	const decl = `<?php namespace PublicAPI;
class Util {
    public static function run() {}
    private static function hidden() {}
    protected static function inherited() {}
    public function regular() {}
}`
	const code = `<?php
namespace Client;
use PublicAPI\Util as Alias;
Alias::run(1);
Alias::hidden();
Alias::inherited();
Alias::regular();
namespace Other;
Alias::run(2);
Util::run(3);
\PublicAPI\Util::run(4);
\Missing\Util::run(5);`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			entry: code, api: decl,
			"file:///src/Unrelated.php": `<?php namespace Client; class Util {public static function run() {}}`,
			"file:///src/Trap.php":      `<?php namespace Other\Missing; class Util {public static function run() {}}`,
		}, cached)
		for _, needle := range []string{"run(1)", "run(4)", "hidden()", "inherited()", "regular()", "run(2)", "run(3)", "run(5)"} {
			at := renamePosition(code[:strings.Index(code, needle)])
			got := idx.Definition(entry, at)
			want := needle == "run(1)" || needle == "run(4)"
			if want && (len(got) != 1 || got[0].URI != api) || !want && len(got) > 0 {
				t.Errorf("cached=%v %s got %+v", cached, needle, got)
			}
		}
	}
}

func TestPHPDispatchGuardsAndCollections(t *testing.T) {
	const entry = "file:///src/Run.php"
	const api = "file:///src/API.php"
	const records = "file:///src/Record.php"
	const defs = `<?php namespace Service;
use Model\Entity;
interface Runner {
    /** @param array<Entity> $items */
    public function run(array $items);
    public function receive(Entity $item);
}
abstract class Base implements Runner {
    /** @var list<Entity> */
    protected array $records;
    protected function pick(): Entity {}
}`
	const model = `<?php namespace Model; class Entity { public function send(int $id) {} }`
	const code = `<?php declare(strict_types=1);
namespace App;
use Service\Base;
use Model\Entity as Record;
abstract class Worker extends Base {
    /** @inheritDoc */
    public function run(array $rows) {
        foreach ($rows as $index => $row) {
            $row->send(1);
            $index->send("not an object");
            $this->receive($row);
        }
        foreach ($this->records as $row) {
            $row->send("bad");
        }
        $row->send("possibly unset");
        $a = $this->pick();
        (static function() use ($a) { $a->send(2); $this->pick(); })();
        (function() { $a->send("not captured"); })();
        (fn ($a) => $a->send("shadowed"));
        (fn () => $a->send(3));
        $a = null;
        $a->send("forgotten");
    }
    public function test($obj) {
        if ($obj instanceof Record) {
            $obj->send(4);
            $obj = null;
            $obj->send("reassigned");
        } else {
            $obj->send("else");
        }
        $obj->send("outside");
        if (!($obj instanceof Record)) { $obj->send("negated"); }
        if ($obj instanceof Record || $x) { $obj->send("or"); }
        if ($x && $obj instanceof Record) { $obj->send(5); }
        if ($this->unknown instanceof Record) { $this->unknown->send(6); }
        $this->unknown->send("expired");
        return $obj instanceof Record ? $obj->send(7) : $obj->send("alternative");
    }
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			entry: code, api: defs, records: model,
			"file:///src/Wrong.php": `<?php namespace App; class Record { public function send(int $n) {} }`,
		}, cached)
		for i := 0; i < len(code); i++ {
			rest := code[i:]
			if !strings.HasPrefix(rest, "send(") {
				continue
			}
			valid := rest[5] != '"' || strings.HasPrefix(rest, `send("bad")`)
			got := idx.Definition(entry, renamePosition(code[:i]))
			if valid && (len(got) != 1 || got[0].URI != records) || !valid && len(got) > 0 {
				t.Errorf("cached=%v %.24s got %v", cached, rest, got)
			}
		}
		got := idx.Definition(entry, renamePosition(code[:strings.Index(code, "receive(")]))
		if len(got) != 1 || got[0].URI != api {
			t.Errorf("interface: %v", got)
		}
		if refs := idx.References(t.Context(), records, renamePosition(model[:strings.Index(model, "send(")]), false); len(refs) != 8 {
			t.Errorf("refs: %v", refs)
		}
		if diagnostics := idx.PHPTypeProblems(t.Context(), entry); len(diagnostics) != 1 || diagnostics[0].Range.Start != renamePosition(code[:strings.Index(code, `"bad"`)]) {
			t.Errorf("diagnostics: %v", diagnostics)
		}
		if err := idx.Update(api, []byte(strings.ReplaceAll(defs, "Entity", "Unresolved"))); err != nil {
			t.Fatal(err)
		}
		for _, token := range []string{"send(1)", "send(2)", "send(3)", `send("bad")`} {
			if got := idx.Definition(entry, renamePosition(code[:strings.Index(code, token)])); len(got) > 0 {
				t.Errorf("stale %s got %v", token, got)
			}
		}
	}
}

func TestPHPImportsAreExact(t *testing.T) {
	const entry = "file:///src/Using.php"
	const api = "file:///src/Api.php"
	const defs = `<?php namespace Vendor; class Action { public static function work() {} } function execute() {}`
	const code = `<?php
namespace Client {
    use Vendor\{Action as Task, function execute as Task};
    Task::work(1);
    Task(2);
    task::work(11);
    TASK(12);
    Action::work(3);
    \Vendor\Action::work(4);
    \Missing\Action::work(5);
    \Vendor\Action(6);
    \Vendor\Action\work(7);
}
namespace Internal {
    Task::work(8);
    Task(9);
    \Vendor\execute(10);
}`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			entry: code, api: defs,
			"file:///src/Trap.php":  `<?php namespace Internal; class Action { public static function work() {} }`,
			"file:///src/Case.php":  `<?php namespace Client; class task { public static function work() {} }`,
			"file:///src/Wrong.php": `<?php namespace Client\Missing; class Action { public static function work() {} }`,
		}, cached)
		for _, tc := range []struct{ token, decl string }{
			{"Task::work(1)", "Action {"}, {"work(1)", "work()"}, {"Task(2)", "execute()"}, {"work(11)", "work()"}, {"TASK(12)", "execute()"},
			{"Action::work(3)", ""}, {"work(3)", ""}, {"Action::work(4)", "Action {"}, {"work(4)", "work()"},
			{"Action::work(5)", ""}, {"work(5)", ""}, {"Action(6)", ""}, {"work(7)", ""}, {"Task::work(8)", ""}, {"work(8)", ""}, {"Task(9)", ""}, {"execute(10)", "execute()"},
		} {
			got := idx.Definition(entry, renamePosition(code[:strings.Index(code, tc.token)]))
			if tc.decl == "" && len(got) > 0 || tc.decl != "" && (len(got) != 1 || got[0].URI != api || got[0].Range.Start != renamePosition(defs[:strings.Index(defs, tc.decl)])) {
				t.Errorf("cached=%v %s got %v", cached, tc.token, got)
			}
		}
	}
}

func TestPHPAmbiguousReceivers(t *testing.T) {
	const caller = "file:///src/Use.php"
	const decls = "file:///src/Types.php"
	const source = `<?php namespace Demo;
class Base { public function run(int $x) {} }
class Overridden extends Base { public function Run(int $x) {} }
class Both extends Base { use First, Second; }
class Partial extends Base { use Unavailable; }
class Loop extends Loop {}
trait First { public function run(int $x) {} }
trait Second { public function run(int $x) {} }`
	const code = `<?php declare(strict_types=1);
namespace Demo;
function check(Overridden $mixed, Both $both, Partial $partial, Loop $cycle, Base $known) {
    $mixed->run("case");
    $both->run("conflict");
    $partial->run("missing trait");
    $cycle->run("cycle");
    $known->run(1);
}`
	idx := namespaceProject(t, map[string]string{caller: code, decls: source}, true)
	check := func(token string, n int) {
		t.Helper()
		got := idx.Definition(caller, renamePosition(code[:strings.Index(code, token)]))
		if len(got) != n {
			t.Errorf("%s: %v", token, got)
		}
	}
	for _, name := range []string{"case", "conflict", "missing trait", "cycle"} {
		check(`run("`+name+`")`, 0)
	}
	if issues := idx.PHPTypeProblems(t.Context(), caller); len(issues) > 0 {
		t.Errorf("issues: %v", issues)
	}
	check("run(1)", 1)
	const duplicate = "file:///src/Other.php"
	if err := idx.Update(duplicate, []byte(`<?php namespace demo; class bASe {}`)); err != nil {
		t.Fatal(err)
	}
	check("run(1)", 0)
	idx.Remove(duplicate)
	check("run(1)", 1)
}
