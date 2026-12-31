package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPHPMethodDispatch(t *testing.T) {
	const api = "file:///src/Model.php"
	const caller = "file:///src/Controller.php"
	const model = `<?php namespace Domain;
class Song {
    public function play(int $n) {}
    function playlist() {}
    private function playSecret() {}
    protected function playProtected() {}
    public static function playStatic() {}
}`
	const code = `<?php namespace Music;
use Domain\Song as Track;
class Radio { function play() {} }
$globalSong = new Track;
function isolated() { $globalSong->play(7); }
/** @param Track $copy */
function demo(?Track $song, $copy, $unknown) {
    $song?->play(1);
    $copy->play(2);
    $new = new Track;
    $new->play(3);
    $song->play;
    $song->playSecret();
    $unknown->play(4);
}
/** @param Track $radio */
function another(Radio $radio) { $radio->play(); }
function changed(Track $var) { $var = new Radio; $var->play(5); }
function absolute(\Domain\Song $song) { $song->play(6); }`
	files := map[string]string{api: model, caller: code, "file:///other/Model.php": model}
	at := func(needle string) protocol.Position { return renamePosition(code[:strings.Index(code, needle)]) }
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, tc := range []struct{ needle, uri, decl string }{
			{"Track $song", api, "Song {"}, {"Track $copy", api, "Song {"},
			{"play(1)", api, "play("}, {"play(2)", api, "play("}, {"play(3)", api, "play("}, {"play(6)", api, "play("},
			{"play();", caller, "play() {}"},
		} {
			want := renamePosition(files[tc.uri][:strings.Index(files[tc.uri], tc.decl)])
			got := idx.Definition(caller, at(tc.needle))
			if len(got) != 1 || got[0].URI != tc.uri || got[0].Range.Start != want {
				t.Fatalf("cached=%v %s: %+v", cached, tc.needle, got)
			}
		}
		for _, needle := range []string{"playSecret(", "play;", "play(4)", "play(5)", "play(7)"} {
			if got := idx.Definition(caller, at(needle)); len(got) != 0 {
				t.Fatalf("unexpected target for %s: %v", needle, got)
			}
		}
		pos := renamePosition(model[:strings.Index(model, "play(")])
		if refs := idx.References(t.Context(), api, pos, false); len(refs) != 4 {
			t.Fatalf("instance references %+v", refs)
		}
		if hover := idx.PHPHover(caller, at("$copy->")); hover == nil || hover.Contents != `\Domain\Song $copy` {
			t.Fatalf("hover %+v", hover)
		}
		for _, prefix := range []string{"pla", ""} {
			text := strings.Replace(code, "play(2)", prefix, 1)
			if err := idx.Update(caller, []byte(text)); err != nil {
				t.Fatal(err)
			}
			offset := strings.Index(text, "$copy->") + len("$copy->") + len(prefix)
			var labels []string
			for _, item := range idx.Complete(caller, text, renamePosition(text[:offset])) {
				labels = append(labels, item.Label)
			}
			if !slices.Equal(labels, []string{"play", "playlist"}) {
				t.Fatalf("prefix=%q completion %q", prefix, labels)
			}
		}
		const duplicate = "file:///src/Conflicting.php"
		if err := idx.Update(duplicate, []byte(model)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, at("play(1)")); len(got) != 0 {
			t.Fatalf("ambiguous class: %+v", got)
		}
		idx.Remove(duplicate)
		idx.Remove(api)
		if got := idx.Definition(caller, at("play(1)")); len(got) != 0 {
			t.Fatalf("leaked across roots: %+v", got)
		}
		idx.Remove(caller)
		idx.Remove("file:///other/Model.php")
		if usage := idx.Usage("php"); usage.Files != 0 || usage.Bytes != 0 {
			t.Fatalf("unreleased PHP index: %+v", usage)
		}
	}
}

func TestPHPStrictLiterals(t *testing.T) {
	const caller = "file:///src/Caller.php"
	const api = "file:///src/Helper.php"
	const defs = `<?php namespace Lib; class Helper {
    public static function scale(int $n) {}
    public function set(?string $name, float $rate) {}
}`
	const code = `<?php declare(strict_types = 1);
namespace Demo;
use Lib\Helper as Tool;
function flag(bool $ok) {}
function run(Tool $h) {
    echo "😀"; Tool::scale("oops");
    flag(42);
    $h->set(false, 3);
    $h->set("x", "bad");
    $h->set("x", 1.25);
    flag(true);
    Tool::scale(n: "named");
    Tool::scale($dynamic);
}`
	idx := namespaceProject(t, map[string]string{api: defs, caller: code}, true)
	items := idx.PHPTypeProblems(t.Context(), caller)
	want := []string{`"oops"`, "42);", "false", `"bad"`, `"named"`}
	if len(items) != len(want) {
		t.Fatalf("diagnostics %+v", items)
	}
	for i, needle := range want {
		if items[i].Code != "php.argument" || items[i].Range.Start != renamePosition(code[:strings.Index(code, needle)]) {
			t.Fatalf("%s: %+v", needle, items[i])
		}
	}
	if err := idx.Update(api, []byte(strings.Replace(defs, "int $n", "string $n", 1))); err != nil {
		t.Fatal(err)
	}
	if items := idx.PHPTypeProblems(t.Context(), caller); len(items) != 3 {
		t.Fatalf("stale signature %+v", items)
	}
	for _, src := range []string{strings.Replace(code, "strict_types = 1", "strict_types = 0", 1), `<?php declare(strict_types=1); namespace Demo; use Lib\Helper as Tool; Tool::scale("ok");`} {
		if err := idx.Update(caller, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if items := idx.PHPTypeProblems(t.Context(), caller); len(items) != 0 {
			t.Fatalf("diagnostics %+v", items)
		}
	}
}

func TestPHPNamedScalarSignatures(t *testing.T) {
	const caller = "file:///src/Main.php"
	const api = "file:///src/Lib.php"
	const defs = `<?php namespace Api;
    class Lib {
        public static function run(int $n, ?string $label = null, string | float $value = 1, bool $option = null) {}
        public static function spread(int ...$n) {}
    }`
	const code = `<?php declare(strict_types=1);
    namespace App;
    use Api\Lib as L;
    function test($v) {
        L::run(/* hi */ value: 2, n: 1, option: null, label: null);
        L::run(1, label: "ok", value: 1.25);
        echo "😀"; L::run(value: /* before */ false, label: $v, n: "bad");
        L::run(n: null);
        L::run(n: 3, label: 45);
        L::run("skip", n: 3);
        L::run(n: "skip", label: "ok", label: $v);
        L::run(n: "skip", unknown: $v);
        L::run(n: "skip", ...$v);
        L::run(value: false);
        L::spread(n: "x");
    }`
	for _, restore := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: code, api: defs}, restore)
		items := idx.PHPTypeProblems(t.Context(), caller)
		want := []string{"false", `"bad"`, "null);\n        L::run(n: 3", "45"}
		if len(items) != len(want) {
			t.Fatalf("restore=%v: %+v", restore, items)
		}
		for i, needle := range want {
			if items[i].Range.Start != renamePosition(code[:strings.Index(code, needle)]) {
				t.Fatalf("want %s: %+v", needle, items)
			}
		}
		// Moving the two optional parameter names changes the binding without
		// changing the callee location or the caller text.
		changed := strings.NewReplacer("$label", "$value", "$value", "$label").Replace(defs)
		if err := idx.Update(api, []byte(changed)); err != nil {
			t.Fatal(err)
		}
		got := idx.PHPTypeProblems(t.Context(), caller)
		if len(got) != 6 {
			t.Fatalf("updated: %+v", got)
		}
	}
}
