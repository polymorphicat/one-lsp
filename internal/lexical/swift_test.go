package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func swiftAt(text, marker string) protocol.Position {
	before, _, ok := strings.Cut(text, marker)
	if !ok {
		panic("missing Swift marker " + marker)
	}
	return renamePosition(before)
}

func TestSwiftBindings(t *testing.T) {
	const uri = "file:///src/App.swift"
	const source = `func blend(_ seed: Int, by amount: Int) -> Int {
    let old = seed
    let seed = seed + amount
    if seed > 2 {
        let seed = old
        print(seed)
    }
    return seed
}
let answer = blend(2, by: 3)
func check(_ x: Int?, values: [Int]) -> Int {
    if let x = x { print(x) } else { print(x) }
    for x in values { print(x) }
    guard let x = x else { return 0 }
    let doubled = values.map { x in x * 2 }
    return x
}
`
	idx := namespaceProject(t, map[string]string{uri: source}, false)
	pos := func(line, column uint32) protocol.Position { return protocol.Position{Line: line, Character: column} }
	for _, test := range []struct {
		decl protocol.Position
		uses []protocol.Position
	}{
		{pos(0, 13), []protocol.Position{pos(1, 14), pos(2, 15)}},
		{pos(0, 27), []protocol.Position{pos(2, 22)}},
		{pos(1, 8), []protocol.Position{pos(4, 19)}},
		{pos(2, 8), []protocol.Position{pos(3, 7), pos(7, 11)}},
		{pos(4, 12), []protocol.Position{pos(5, 14)}},
		{pos(10, 13), []protocol.Position{pos(11, 15), pos(11, 43), pos(13, 18)}},
		{pos(11, 11), []protocol.Position{pos(11, 25)}},
		{pos(12, 8), []protocol.Position{pos(12, 28)}},
		{pos(13, 14), []protocol.Position{pos(15, 11)}},
		{pos(14, 31), []protocol.Position{pos(14, 36)}},
	} {
		refs := idx.References(t.Context(), uri, test.decl, false)
		if len(refs) != len(test.uses) {
			t.Errorf("references at %v = %v, want %v", test.decl, refs, test.uses)
		}
		for _, at := range test.uses {
			if got := idx.Definition(uri, at); len(got) != 1 || got[0].Range.Start != test.decl {
				t.Errorf("definition at %v = %v, want %v", at, got, test.decl)
			}
		}
	}
	for _, label := range []string{"by amount", "by: 3", "map {"} {
		if got := idx.Definition(uri, swiftAt(source, label)); len(got) != 0 {
			t.Errorf("label or member %s resolved to %v", label, got)
		}
	}
}

func TestSwiftTargetsAndCache(t *testing.T) {
	const caller = "file:///src/Sources/App/Caller.swift"
	const ink = "file:///src/Sources/Ink/Palette/Pen.swift"
	const lib = `public struct Pen { public let hue: Int }
public func draw(_ brush: Pen) -> Int { brush.hue }
func hidden() -> Int { 0 }
private func secret() -> Int { 0 }
`
	const source = `import Ink
func paint(_ brush: Pen) -> Int {
    let x: Pen = brush
    return Ink.draw(x) + draw(brush)
}
func masked(_ Ink: Pen) -> Int { Ink.draw(1) }
func invalid() { hidden(); secret(); Noise.draw(7) }
`
	files := map[string]string{
		caller: source, ink: lib,
		"file:///src/Sources/Noise/Pen.swift":     lib,
		"file:///src/Other/Sources/Ink/Pen.swift": lib,
		"file:///other/Sources/Ink/Pen.swift":     lib,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		call := swiftAt(source, "draw(x)")
		decl := swiftAt(lib, "draw(_")
		typ := swiftAt(lib, "Pen {")
		if got := idx.Declaration(caller, call); len(got) != 1 || got[0].URI != ink || got[0].Range.Start != decl {
			t.Fatalf("cached=%v declaration %v", cached, got)
		}
		if got := idx.SwiftNavigation(caller, call, true, nil); len(got) != 1 || got[0].URI != ink || got[0].Range.Start != decl {
			t.Errorf("implementation %v", got)
		}
		for _, marker := range []string{"Pen) ->", "x) +", "brush)\n"} {
			got := idx.SwiftNavigation(caller, swiftAt(source, marker), false, nil)
			if len(got) != 1 || got[0].URI != ink || got[0].Range.Start != typ {
				t.Errorf("type of %s = %v", marker, got)
			}
		}
		refs := idx.References(t.Context(), ink, decl, false)
		if len(refs) != 2 || refs[0].URI != caller || refs[1].URI != caller || refs[0].Range.Start != call || refs[1].Range.Start != swiftAt(source, "draw(brush)") {
			t.Errorf("references %v", refs)
		}
		for _, marker := range []string{"draw(1)", "hidden()", "secret()", "draw(7)"} {
			if got := idx.Definition(caller, swiftAt(source, marker)); len(got) != 0 {
				t.Errorf("%s unexpectedly resolved to %v", marker, got)
			}
		}
		const extra = "file:///src/Sources/Ink/Other.swift"
		if err := idx.Update(extra, []byte("public func draw(_ n: Int) -> Int { n }")); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, call); len(got) != 0 {
			t.Errorf("ambiguous %v", got)
		}
		idx.Remove(extra)
		if got := idx.Definition(caller, call); len(got) != 1 {
			t.Errorf("after undo %v", got)
		}
		idx.Remove(ink)
		if got := idx.Definition(caller, call); len(got) != 0 {
			t.Errorf("removed target %v", got)
		}
	}
}

func TestSwiftMembersAndOverloads(t *testing.T) {
	const uri = "file:///src/Brush.swift"
	const source = `struct Brush {
    let tint: Int
    func draw(_ tint: Int) -> Int { self.tint + tint }
    func run() -> Int { draw(2) }
}
func draw(_ value: Int) -> Int { value }
func render(_ b: Brush) -> Int { b.draw(7) }
func pick(_ x: Int) -> Int { x }
func pick(_ x: String) -> String { x }
let picked = pick(1)
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{uri: source}, cached)
		for _, tc := range []struct{ use, decl string }{
			{"tint +", "tint: Int\n"}, {"tint }", "tint: Int)"}, {"draw(2)", "draw(_ tint"},
		} {
			got := idx.Definition(uri, swiftAt(source, tc.use))
			if len(got) != 1 || got[0].Range.Start != swiftAt(source, tc.decl) {
				t.Errorf("cached=%v %s = %v", cached, tc.use, got)
			}
		}
		for _, needle := range []string{"draw(7)", "pick(1)"} {
			if got := idx.Definition(uri, swiftAt(source, needle)); len(got) != 0 {
				t.Errorf("unexpected %s = %v", needle, got)
			}
		}
		if !slices.ContainsFunc(idx.Symbols(uri, "draw"), func(s protocol.SymbolInfo) bool { return s.Container == "Brush" && s.Kind == 6 }) {
			t.Error("missing Brush.draw")
		}
	}
}

func TestSwiftImportBoundaries(t *testing.T) {
	const caller = "file:///src/Sources/App/Run.swift"
	const same = "file:///src/Sources/App/Support.swift"
	const lib = "file:///src/Sources/Ink/Pen.swift"
	const source = `import func Ink.draw
func run() {
    draw(1)
    shade()
    secret()
    hidden()
}
`
	idx := namespaceProject(t, map[string]string{
		caller: source,
		same:   "func shade() {}\nfileprivate func secret() {}",
		lib:    "public func draw(_ n: Int) {}\npublic func hidden() {}",
	}, false)
	for _, tc := range []struct{ use, want string }{{"draw\n", lib}, {"draw(1)", lib}, {"shade()", same}, {"secret()", ""}, {"hidden()", ""}} {
		got := idx.Definition(caller, swiftAt(source, tc.use))
		if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0].URI != tc.want) {
			t.Errorf("%s got %v, want %s", tc.use, got, tc.want)
		}
	}
}
