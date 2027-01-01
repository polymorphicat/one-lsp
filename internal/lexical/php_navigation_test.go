package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPHPNavigationDispatchAndTypeAliases(t *testing.T) {
	const caller = "file:///src/client.php"
	const api = "file:///src/api.php"
	const base = "file:///src/base.php"
	const extra = "file:///src/extra.php"
	const impl = "file:///src/impl.php"
	files := map[string]string{
		api: `<?php namespace Paint;
interface Pen { public function draw(int $n): int; }
interface Opaque extends Pen {}
interface Other { public function draw(int $n): int; }
interface NoOne {}`,
		base: `<?php namespace Paint;
class Base { public function draw(int $v): int { return $v; } }
abstract class Hidden implements Pen { abstract public function draw(int $v): int; }
trait Filler { public function draw(int $n): int { return $n; } }`,
		extra: `<?php namespace Paint;
class Green implements Pen { use Filler; }
class Noise implements Other { public function draw(int $v): int { return 0; } }
class BadCount implements Pen { public function draw(int $v, int $extra): int { return 2; } }
class BadType implements Pen { public function draw(string $v): int { return 3; } }
class BadScope implements Pen { private function draw(int $v): int { return 1; } }
class BadStatic implements Pen { public static function draw(int $v): int { return 1; } }
class Holder { public function get(): Pen { return new Green; } }`,
		impl: `<?php namespace Paint;
class Blue extends Base implements Opaque {}
class Red extends Hidden { public function draw(int $value, int $extra = 2): int { return $value; } }
class Light extends Red {}
class White extends Blue { public function draw(int $n): int { return 1; } }`,
		caller: `<?php namespace Client;
use Paint\Pen as Brush;
use Paint\Blue;
use Paint\Holder;
function run(?Brush $brush, Blue $item, Holder $holder, $unknown) {
    $brush?->draw(1);
    $item->draw(2);
    $holder->get()->draw(3);
    $unknown->draw(4);
    $copy = new Blue;
    return $copy->draw(5);
}`,
		"file:///other/api.php": `<?php namespace Paint;
class Outside implements Pen { public function draw(int $n): int { return 7; } }`,
	}
	site := func(uri, mark string) protocol.Position {
		t.Helper()
		before, _, ok := strings.Cut(files[uri], mark)
		if !ok {
			t.Fatal(mark)
		}
		return renamePosition(before)
	}
	check := func(hits []protocol.Location, targets ...string) {
		t.Helper()
		if len(hits) != len(targets)/2 {
			t.Fatalf("expected %v got %+v", targets, hits)
		}
		for i := 0; i < len(targets); i += 2 {
			uri := targets[i]
			start := site(uri, targets[i+1])
			if !slices.ContainsFunc(hits, func(hit protocol.Location) bool { return hit.URI == uri && hit.Range.Start == start }) {
				t.Fatalf("missing %s:%v among %+v", uri, start, hits)
			}
		}
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		for _, m := range []string{"$brush?", "get()"} {
			check(idx.PHPTypeDefinition(caller, site(caller, m), nil), api, "Pen {")
		}
		check(idx.PHPTypeDefinition(caller, site(caller, "$copy->"), nil), impl, "Blue extends")
		check(idx.PHPTypeDefinition(caller, site(caller, "$unknown->"), nil))
		implementations := func(uri, mark string) []protocol.Location {
			return idx.PHPImplementations(t.Context(), uri, site(uri, mark))
		}
		for _, m := range []string{"draw(1)", "draw(3)"} {
			check(implementations(caller, m), base, "draw(int $v)", base, "draw(int $n)", impl, "draw(int $value,", impl, "draw(int $n)")
		}
		check(implementations(caller, "draw(2)"), base, "draw(int $v)", impl, "draw(int $n)")
		check(implementations(caller, "draw(4)"))
		check(implementations(api, "NoOne"))
		check(implementations(api, "Opaque extends"), impl, "Blue extends", impl, "White extends")
		check(implementations(api, "draw(int $n)"), base, "draw(int $v)", base, "draw(int $n)", impl, "draw(int $value,", impl, "draw(int $n)")
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		check(idx.PHPImplementations(cancelled, caller, site(caller, "draw(1)")))
		if err := idx.Update(impl, []byte("<?php namespace Paint; class Blue {}")); err != nil {
			t.Fatal(err)
		}
		check(implementations(caller, "draw(1)"), base, "draw(int $n)")
		if err := idx.Update("file:///src/other.php", []byte("<?php namespace Paint; interface Pen {}")); err != nil {
			t.Fatal(err)
		}
		check(implementations(caller, "draw(1)"))
		check(idx.PHPTypeDefinition(caller, site(caller, "$brush?"), nil))
	}
}
