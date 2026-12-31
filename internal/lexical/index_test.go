package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestImportsAndScope(t *testing.T) {
	idx := New()
	const root = "file:///src/"
	for path, src := range map[string]string{
		"a.ts":           "export function greet(name: string) { return name }\nexport default class User {}\n",
		"parts/index.ts": "export {greet as hi} from '../a.js'\n",
		"ui.tsx": `import U, {greet as hello} from './a'
import * as methods from './parts'
const emoji = "😀"; hello("me")
methods.hi("you")
function inner(hello: () => void){ hello() }
const u = new U()
const label = <span>{hello("you")}</span>
function other(){ const hello = 3; return hello }
missing()
`,
	} {
		if err := idx.Update(root+path, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	const ui = root + "ui.tsx"
	pos := func(l, c uint32) protocol.Position { return protocol.Position{Line: l, Character: c} }
	assert := func(at protocol.Position, uri string, target protocol.Position) {
		t.Helper()
		loc := idx.Definition(ui, at)
		if len(loc) != 1 || loc[0].URI != uri || loc[0].Range.Start != target {
			t.Errorf("at %+v got %+v, want %s %+v", at, loc, uri, target)
		}
	}
	for _, at := range []protocol.Position{pos(0, 11), pos(0, 21), pos(2, 20), pos(3, 8), pos(6, 21)} {
		assert(at, root+"a.ts", pos(0, 16))
	}
	assert(pos(4, 36), ui, pos(4, 15))
	assert(pos(5, 14), root+"a.ts", pos(1, 21))
	assert(pos(7, 44), ui, pos(7, 24))
	at := pos(2, 20)
	for _, include := range []bool{false, true} {
		refs := idx.References(context.Background(), ui, at, include)
		want := 7 // Both sides of the named re-export also refer to greet.
		if include {
			want++
		}
		if len(refs) != want {
			t.Fatalf("include=%t got %+v", include, refs)
		}
		for _, col := range []uint32{8, 17} {
			if !slices.ContainsFunc(refs, func(l protocol.Location) bool {
				return l.URI == root+"parts/index.ts" && l.Range.Start == pos(0, col)
			}) {
				t.Fatalf("missing re-export at %d: %+v", col, refs)
			}
		}
		found := false
		for _, loc := range refs {
			if loc.URI == ui && loc.Range.Start == at {
				found = true
			}
		}
		if !found {
			t.Fatalf("wrong UTF-16 column in %+v", refs)
		}
	}
	if err := idx.Update(root+"a.ts", []byte("\nexport function greet() {}")); err != nil {
		t.Fatal(err)
	}
	assert(at, root+"a.ts", pos(1, 16))
	idx.Remove(root + "a.ts")
	for _, at := range []protocol.Position{at, pos(8, 2)} {
		if got := idx.Definition(ui, at); len(got) > 0 {
			t.Fatal(got)
		}
	}
}

func TestUnresolvedExports(t *testing.T) {
	for _, path := range []string{"./b", "unrelated", "../outside", "./c"} {
		idx := New()
		for name, code := range map[string]string{
			"b.ts": "export {f} from './c'",
			"c.ts": "export {f} from './b'",
			"d.ts": "export function f() {}",
			"a.ts": strings.ReplaceAll("import {f} from 'PATH'\nf()", "PATH", path),
		} {
			if err := idx.Update("file:///src/"+name, []byte(code)); err != nil {
				t.Fatal(err)
			}
		}
		if got := idx.Definition("file:///src/a.ts", protocol.Position{Line: 1}); len(got) != 0 {
			t.Fatal(got)
		}
	}
}

func TestLoopBindings(t *testing.T) {
	const uri = "file:///src/sync.ts"
	idx := New()
	const src = `const item = 0
for (const item of items) {
    await verify(item)
    await write(item)
    for (let item in obj) { use(item) }
    use(item)
}
for (item of items) { use(item) }
use(item)
for (const local of items) { use(local) }
use(local)`
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	pos := func(l, c uint32) protocol.Position { return protocol.Position{Line: l, Character: c} }
	for _, tc := range []struct{ at, want protocol.Position }{
		{pos(2, 17), pos(1, 11)}, {pos(3, 16), pos(1, 11)}, {pos(4, 32), pos(4, 13)},
		{pos(5, 8), pos(1, 11)}, {pos(7, 5), pos(0, 6)}, {pos(7, 26), pos(0, 6)}, {pos(8, 4), pos(0, 6)},
	} {
		got := idx.Definition(uri, tc.at)
		if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != tc.want {
			t.Errorf("at %+v got %+v, want %+v", tc.at, got, tc.want)
		}
	}
	if got := idx.Definition(uri, pos(10, 4)); len(got) != 0 {
		t.Errorf("loop binding leaked: %+v", got)
	}
	refs := idx.References(context.Background(), uri, pos(3, 16), false)
	if len(refs) != 3 {
		t.Fatalf("expected only 3 references in outer loop, got %+v", refs)
	}
}
