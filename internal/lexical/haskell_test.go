package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestHaskellScopes(t *testing.T) {
	const uri = "file:///src/Main.hs"
	clean := strings.NewReplacer("§", "", "¤", "")
	for _, tc := range []struct{ name, text string }{
		{"argument", "cost ¤item = §item + 1"},
		{"unicode", "show' ¤item = (\"🍏\", §item)"},
		{"forward", "cost x = §scale x\n¤scale x = x * 2"},
		{"recursion", "¤cost x = if x == 0 then 0 else §cost (x - 1)"},
		{"where", "cost x = §scale x where ¤scale y = 2 * y"},
		{"capture", "cost ¤x = scale 2 where scale y = §x * y"},
		{"shadow", "cost x = let ¤x = 0 in §x"},
		{"recursive let", "f x = let { g y = §h y; ¤h y = y + x } in g x"},
		{"let pattern", "f p = let (a, ¤b) = p in a + §b"},
		{"as pattern", "f ¤pair@(a,b) = (§pair,a,b)"},
		{"list pattern", "f (x:¤xs) = §xs"},
		{"constructor match", "f (Just ¤x) = §x"},
		{"case arm", "f x = case x of { Just ¤x -> §x; Nothing -> 0 }"},
		{"case arm isolation", "f ¤x = case x of { Just x -> x; Nothing -> §x }"},
		{"lambda", "f x = map (\\¤x -> §x + 1) x"},
		{"pattern guard", "f x | Just ¤x <- x, §x > 0 = x"},
		{"guard isolation", "f ¤x | Just x <- x = x\n    | otherwise = §x"},
		{"generator input", "f ¤x = [ x | x <- §x ]"},
		{"generator result", "f x = [ §x | ¤x <- x ]"},
		{"do input", "f ¤x = do { x <- §x; pure x }"},
		{"do result", "f x = do { ¤x <- x; pure §x }"},
		{"do let", "f x = do { let { ¤val = x }; pure §val }"},
		{"separate equations", "f (Just x) = x\nf Nothing = §x"},
		{"no let leak", "f x = (let y = x in y) + §y"},
		{"no type variable capture", "f a = (a :: §a)"},
		{"record label", "f x r = r { §x = x }"},
		{"record pun", "f C{¤x} = §x"},
		{"record wildcard", "f x C{..} = §x"},
		{"string", "f x = \"§x\""},
		{"comment", "f x = x -- §x"},
		{"duplicate", "x = 0\nx = 1\ny = §x"},
		{"nonadjacent equations", "f True = 1\ng x = §f x\nf False = 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := namespaceProject(t, map[string]string{uri: clean.Replace(tc.text)}, false)
			pos := func(marker string) protocol.Position {
				prefix, _, _ := strings.Cut(tc.text, marker)
				return renamePosition(clean.Replace(prefix))
			}
			at := pos("§")
			got := idx.Definition(uri, at)
			if !strings.Contains(tc.text, "¤") {
				if len(got) != 0 {
					t.Fatalf("unexpected target %+v", got)
				}
				return
			}
			want := pos("¤")
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("at %+v want %+v, got %+v", at, want, got)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(loc protocol.Location) bool { return loc.Range.Start == at }) {
				t.Fatalf("missing reverse reference at %+v in %+v", at, refs)
			}
		})
	}
}

func TestHaskellPointFree(t *testing.T) {
	const uri = "file:///src/Main.hs"
	const src = "step :: Num a => a -> a\nstep = (+ 1)\nnext = \\x -> x + 2\ncount = 3\nuse = step (next count)\n"
	idx := namespaceProject(t, map[string]string{uri: src}, false)
	for _, tc := range []struct {
		column uint32
		body   int
	}{
		{6, 1}, {12, 2}, {17, -1},
	} {
		at := protocol.Position{Line: 4, Character: tc.column}
		got := idx.HaskellImplementation(uri, at)
		if tc.body < 0 {
			if len(got) != 0 {
				t.Fatalf("ordinary value has an implementation %+v", got)
			}
		} else if len(got) != 1 || got[0].URI != uri || int(got[0].Range.Start.Line) != tc.body {
			t.Fatalf("expected function on line %d, got %+v", tc.body, got)
		}
	}
}

func TestHaskellQualifiedPointFree(t *testing.T) {
	const lib = "file:///src/src/Paint/Ink.hs"
	const caller = "file:///src/src/Paint/Canvas.hs"
	const source = `module Paint.Ink (Ink, draw, erase) where
newtype Ink = Ink Int
draw, erase :: Num a => a -> a
draw = (+ 1)
erase = negate
`
	const code = `module Paint.Canvas where
import Paint.Ink (Ink)
import qualified Paint.Ink as I
import qualified Data.List as L
render = L.map (I.draw . I.erase) . reverse
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{lib: source, caller: code}, cached)
		for _, tc := range []struct {
			name      string
			col, line uint32
		}{
			{"draw", 0, 3}, {"erase", 6, 4},
		} {
			at := renamePosition(code[:strings.Index(code, tc.name)])
			sig := protocol.Position{Line: 2, Character: tc.col}
			body := protocol.Position{Line: tc.line}
			check := func(got []protocol.Location, want protocol.Position) {
				t.Helper()
				if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want {
					t.Fatalf("cached=%t %s want %+v, got %+v", cached, tc.name, want, got)
				}
			}
			check(idx.Definition(caller, at), body)
			check(idx.HaskellImplementation(caller, at), body)
			check(idx.HaskellDeclaration(caller, at), sig)
			refs := idx.Highlights(t.Context(), lib, sig)
			if len(refs) != 3 || refs[0].Range.Start.Line != 0 || refs[1].Range.Start != sig || refs[2].Range.Start != body {
				t.Fatalf("expected one export, signature and definition for %s, got %+v", tc.name, refs)
			}
		}
	}
}

func TestHaskellImportsAndEquations(t *testing.T) {
	const caller = "file:///src/app/Main.hs"
	const lib = "file:///src/src/Paint/Ink.hs"
	const source = `module Paint.Ink (draw, shade) where
draw, shade :: Int -> Int
draw 0 = 0
draw n = draw (n - 1) + 2
shade x = x
hidden x = x
`
	const code = `module Main where
import qualified Paint.Ink as P
import Paint.Ink (shade)
run n = P.draw (shade n)
cost shade = shade 1
`
	files := map[string]string{
		caller: code, lib: source,
		"file:///src/Unused.hs":          "module Unused where\ndraw x = 0",
		"file:///other/src/Paint/Ink.hs": source,
	}
	pos := func(l, c uint32) protocol.Position { return protocol.Position{Line: l, Character: c} }
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		check := func(got []protocol.Location, uri string, positions ...protocol.Position) {
			t.Helper()
			if len(got) != len(positions) {
				t.Fatalf("cached=%t want %s %+v, got %+v", cached, uri, positions, got)
			}
			for i, want := range positions {
				if got[i].URI != uri || got[i].Range.Start != want {
					t.Fatalf("cached=%t want %s %+v, got %+v", cached, uri, positions, got)
				}
			}
		}
		at := pos(3, 10)
		check(idx.Definition(caller, at), lib, pos(2, 0))
		check(idx.HaskellDeclaration(caller, at), lib, pos(1, 0))
		check(idx.HaskellImplementation(caller, at), lib, pos(2, 0), pos(3, 0))
		check(idx.Definition(caller, pos(3, 8)), caller, pos(1, 30))
		check(idx.Definition(caller, pos(2, 18)), lib, pos(4, 0))
		check(idx.HaskellDeclaration(caller, pos(3, 16)), lib, pos(1, 6))
		check(idx.Definition(caller, pos(4, 13)), caller, pos(4, 5))
		check(idx.HaskellImplementation(caller, pos(4, 13)), "")
		check(idx.Highlights(t.Context(), lib, pos(1, 0)), lib, pos(0, 18), pos(1, 0), pos(2, 0), pos(3, 0), pos(3, 9))
		refs := idx.References(t.Context(), caller, at, false)
		if len(refs) != 5 || refs[0].URI != caller || refs[0].Range.Start != at {
			t.Fatalf("incorrect equation references %+v", refs)
		}
		if syms := idx.Symbols(lib, "draw"); len(syms) != 1 || syms[0].Kind != 12 {
			t.Fatalf("equations were not grouped %+v", syms)
		}
		if idx.ScopeAt(protocol.FilePath(caller), at) != Imports {
			t.Fatal("qualified call did not request its import")
		}
		before := idx.DiskFile(caller)
		idx.Remove(lib)
		check(idx.Definition(caller, at), "")
		if err := idx.Update(lib, []byte("\n"+source)); err != nil {
			t.Fatal(err)
		}
		check(idx.Definition(caller, at), lib, pos(3, 0))
		check(idx.HaskellDeclaration(caller, at), lib, pos(2, 0))
		if before != idx.DiskFile(caller) {
			t.Fatal("supplier update replaced the consumer")
		}
	}
}

func TestHaskellImportBoundaries(t *testing.T) {
	const caller = "file:///src/Main.hs"
	const lib = "file:///src/Paint/Ink.hs"
	const source = "module Paint.Ink (draw, erase) where\ndraw x = x\nerase x = x\nprivate x = x"
	for _, tc := range []struct {
		code  string
		found bool
	}{
		{"import Paint.Ink\nf = §draw 1", true},
		{"import Paint.Ink\nf = Paint.Ink.§draw 1", true},
		{"import Paint.Ink (draw)\nf = §draw 1", true},
		{"import Paint.Ink as P (draw)\nf = P.§draw 1", true},
		{"import qualified Paint.Ink as P hiding (erase)\nf = P.§draw 1", true},
		{"import Paint.Ink qualified as P\nf = P.§draw 1", true},
		{"import Paint.Ink\nimport Paint.Ink (draw)\nf = §draw 1", true},
		{"import Paint.Ink\nimport Other hiding (draw)\nf = §draw 1", true},
		{"import Paint.Ink\nimport \"external\" Other hiding (draw)\nf = §draw 1", true},
		{"import Paint.Ink (erase)\nf = §draw 1", false},
		{"import Paint.Ink ()\nf = Paint.Ink.§draw 1", false},
		{"import Paint.Ink hiding (draw)\nf = §draw 1", false},
		{"import qualified Paint.Ink as P\nf = §draw 1", false},
		{"import qualified Paint.Ink as P\nf = Paint.Ink.§draw 1", false},
		{"import qualified Paint.Ink as P (erase)\nf = P.§draw 1", false},
		{"import qualified Paint.Ink as P hiding (draw)\nf = P.§draw 1", false},
		{"import Paint.Ink (draw)\nimport Other (draw)\nf = §draw 1", false},
		{"import Paint.Ink\nimport Other\nf = §draw 1", false},
		{"import qualified Paint.Ink as P\nimport qualified Other as P\nf = P.§draw 1", false},
		{"import Paint.Ink\nf = §private 1", false},
		{"import Wrong\nf = §draw 1", false},
		{"import \"external\" Paint.Ink (draw)\nf = §draw 1", false},
		{"import Paint.Ink\nimport \"external\" Paint.Ink (draw)\nf = §draw 1", false},
		{"import qualified Paint.Ink as P\nimport qualified \"external\" Other as P\nf = P.§draw 1", false},
		{"f = Paint.Ink.§draw 1", false},
		{"f = §draw 1", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			before, after, _ := strings.Cut(tc.code, "§")
			idx := namespaceProject(t, map[string]string{
				caller: before + after, lib: source,
				"file:///src/Wrong.hs": source,
				"file:///src/Other.hs": "module Other where\ndraw x = 0",
			}, false)
			at := renamePosition(before)
			got := idx.Definition(caller, at)
			if tc.found {
				if len(got) != 1 || got[0].URI != lib || got[0].Range.Start.Line != 1 {
					t.Fatalf("wrong import %+v", got)
				}
			} else if len(got) != 0 || len(idx.HaskellDeclaration(caller, at)) != 0 || len(idx.HaskellImplementation(caller, at)) != 0 {
				t.Fatalf("unexpected import at %+v: %+v", at, got)
			}
		})
	}
}

func TestHaskellAmbiguousSourceDirectories(t *testing.T) {
	const caller = "file:///src/app/Main.hs"
	const lib = "file:///src/src/Paint/Ink.hs"
	const code = "import qualified Paint.Ink as I\nf = I.draw 1"
	idx := namespaceProject(t, map[string]string{
		caller: code, lib: "module Paint.Ink where\ndraw x = x",
	}, false)
	at := renamePosition(code[:strings.Index(code, "draw")])
	// Even an unloaded file in another source directory prevents a unique
	// choice, regardless of which copy was opened first.
	idx.SetManifest(func(path string) bool {
		return path == protocol.FilePath(lib) || path == "/src/Paint/Ink.hs"
	})
	if got := idx.Definition(caller, at); len(got) != 0 {
		t.Fatalf("picked a copy despite a conflicting module: %+v", got)
	}
	idx.SetManifest(nil)
	if got := idx.Definition(caller, at); len(got) != 1 || got[0].URI != lib {
		t.Fatalf("missing unique module after conflict removed: %+v", got)
	}
}

func TestHaskellInstanceMethodsStayInTheirInstance(t *testing.T) {
	const uri = "file:///src/Ink.hs"
	const code = `module Ink where
paint x = x
instance Draw Black where
    draw = paint
instance Draw Blue where
    draw 0 = paint 0
    draw x = draw x
ask = draw sample
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{uri: code}, cached)
		pos := func(line, col uint32) protocol.Position { return protocol.Position{Line: line, Character: col} }
		for _, p := range []struct{ at, want protocol.Position }{
			{pos(3, 4), pos(3, 4)}, {pos(5, 4), pos(5, 4)}, {pos(6, 4), pos(5, 4)},
			{pos(3, 11), pos(1, 0)}, {pos(5, 13), pos(1, 0)}, {pos(6, 18), pos(6, 9)},
		} {
			if got := idx.Definition(uri, p.at); len(got) != 1 || got[0].Range.Start != p.want {
				t.Errorf("cached=%v %+v: %+v", cached, p, got)
			}
		}
		for _, at := range []protocol.Position{pos(6, 13), pos(7, 6)} {
			if got := idx.Definition(uri, at); len(got) != 0 {
				t.Errorf("inferred dispatch %+v at %+v", got, at)
			}
		}
		if got := idx.HaskellImplementation(uri, pos(5, 4)); len(got) != 2 || got[0].Range.Start != pos(5, 4) || got[1].Range.Start != pos(6, 4) {
			t.Errorf("equations %+v", got)
		}
		if refs := idx.References(t.Context(), uri, pos(3, 4), false); len(refs) != 0 {
			t.Errorf("unrelated instance %+v", refs)
		}
	}
}
