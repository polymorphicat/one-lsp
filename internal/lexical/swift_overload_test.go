package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A file's own top-level function participates in the same overload set as
// declarations in sibling files of the same target.
func TestSwiftSiblingOverloadWithLocalCandidate(t *testing.T) {
	const caller = "file:///src/Sources/App/Caller.swift"
	const sibling = "file:///src/Sources/App/Text.swift"
	const source = `func paint(_ value: Int) -> Int { value }
func preview() -> String { paint("blue") }
func number() -> Int { paint(1) }
`
	const overload = "func paint(_ value: String) -> String { value }"
	call := swiftAt(source, "paint(\"blue\")")
	number := swiftAt(source, "paint(1)")
	decl := swiftAt(source, "paint(_")
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			caller:                                 source,
			sibling:                                overload,
			"file:///src/Sources/Noise/Text.swift": overload,
			"file:///other/Sources/App/Text.swift": overload,
		}, cached)
		scan := idx.DiskFile(caller)
		check := func() {
			t.Helper()
			for _, got := range [][]protocol.Location{
				idx.Definition(caller, call), idx.SwiftNavigation(caller, call, true, nil),
			} {
				if len(got) > 1 || len(got) == 1 && (got[0].URI != sibling || got[0].Range.Start != decl) {
					t.Errorf("cached=%v selected Int overload for String argument: %v", cached, got)
				}
			}
			for _, ref := range idx.References(t.Context(), caller, decl, false) {
				if ref.URI == caller && ref.Range.Start == call {
					t.Errorf("cached=%v attributed a String call to the Int overload", cached)
				}
			}
		}
		check()
		idx.Remove(sibling)
		if got := idx.Definition(caller, number); len(got) != 1 || got[0].URI != caller || got[0].Range.Start != decl {
			t.Errorf("cached=%v unrelated target masked a unique declaration: %v", cached, got)
		}
		if err := idx.Update(sibling, []byte(overload)); err != nil {
			t.Fatal(err)
		}
		check()
		if idx.DiskFile(caller) != scan {
			t.Error("replacing a sibling changed the caller scan")
		}
	}
}

func TestSwiftOverloadOnDemand(t *testing.T) {
	const caller = "file:///src/Sources/App/Caller.swift"
	const source = `private func paint(_ value: Int) {}
func preview() { let callback = paint }
func invoke(_ paint: () -> Void) { paint() }
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: source}, cached)
		at := swiftAt(source, "paint }")
		path := protocol.FilePath(caller)
		if idx.ScopeAt(path, at) != Namespace || idx.LookupName(path, at) != "paint" {
			t.Fatal("top-level use did not request sibling candidates")
		}
		if got := idx.Definition(caller, at); len(got) != 1 || got[0].Range.Start != swiftAt(source, "paint(_") {
			t.Fatalf("private declaration = %v", got)
		}
		supplied := false
		got := idx.SwiftNavigation(caller, at, true, func(name string) {
			supplied = true
			if name != "paint" {
				t.Fatalf("requested %q", name)
			}
			if err := idx.Update("file:///src/Sources/App/More.swift", []byte("func paint(_ value: String) {}")); err != nil {
				t.Fatal(err)
			}
		})
		if !supplied || len(got) != 0 {
			t.Errorf("cached=%v supplied=%v ambiguous function value = %v", cached, supplied, got)
		}
		local := swiftAt(source, "paint()")
		if got := idx.Definition(caller, local); idx.ScopeAt(path, local) != Local || len(got) != 1 || got[0].Range.Start != swiftAt(source, "paint:") {
			t.Errorf("shadowing parameter = %v", got)
		}
	}
}

func TestSwiftCallsInsideMembers(t *testing.T) {
	const caller = "file:///src/Sources/App/Reader.swift"
	const lib = "file:///src/Sources/App/Support.swift"
	const source = `struct Reader {
    let limit: Int
    init() {
        do { try open() }
        catch Failure.file(let path) { report(path) }
        catch Failure.callback(let report) { report(2) }
    }
    var result: Count {
        switch mode {
        case .report: return report(1)
        case .callback(let report): return report(3)
        case let .delayed(report): return report(5)
        case limit: return limit
        }
    }
}
extension Reader {
    func read() {
        guard let arg = try parse("input", at: 0).first else { return }
    }
}
struct Other { func read() { report(4) } }
`
	const support = `typealias Count = Int
func report(_ value: Int) -> Int { value }
func parse(_ input: String, at index: Int) -> [String] { [] }
extension Other { func report(_ n: Int) {} }
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: source, lib: support}, cached)
		for _, tc := range []struct{ use, decl string }{
			{"report(path)", "report(_ value"}, {"report(1)", "report(_ value"}, {"parse(\"input", "parse(_ input"},
		} {
			at, want := swiftAt(source, tc.use), swiftAt(support, tc.decl)
			for _, got := range [][]protocol.Location{idx.Definition(caller, at), idx.Declaration(caller, at), idx.SwiftNavigation(caller, at, true, nil)} {
				if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != want {
					t.Errorf("cached=%v %s = %v", cached, tc.use, got)
				}
			}
		}
		for _, tc := range []struct{ use, decl string }{
			{"report(2)", "report) { report"}, {"report(3)", "report): return"},
			{"report(5)", "report): return report(5)"}, {"limit\n", "limit: Int"},
		} {
			if got := idx.Definition(caller, swiftAt(source, tc.use)); len(got) != 1 || got[0].URI != caller || got[0].Range.Start != swiftAt(source, tc.decl) {
				t.Errorf("pattern binding for %s = %v", tc.use, got)
			}
		}
		if got := idx.Definition(caller, swiftAt(source, "report(4)")); len(got) != 0 {
			t.Errorf("extension member shadowed free function: %v", got)
		}
		if refs := idx.References(t.Context(), lib, swiftAt(support, "report(_ value"), false); len(refs) != 2 {
			t.Errorf("free function references = %v", refs)
		}
		if got := idx.Symbols(lib, "Count"); len(got) != 1 || got[0].Kind != 26 {
			t.Errorf("type alias symbol = %v", got)
		}
		if got := idx.SwiftNavigation(caller, swiftAt(source, "result:"), false, nil); len(got) != 1 || got[0].URI != lib || got[0].Range.Start != swiftAt(support, "Count =") {
			t.Errorf("type alias target = %v", got)
		}
	}
}

func TestSwiftArithmeticCallReceiver(t *testing.T) {
	const target = "file:///src/Sources/Ink/Color.swift"
	const caller = "file:///src/Sources/App/Canvas.swift"
	const decl = "public func tint(_ n: Int) -> Int { n + 1 }"
	const source = `import Ink
func paint() -> Int { Ink.tint(1) + 2 * Ink.tint(3) - Ink.tint(5) }
func local(_ Ink: Brush) -> Int { 4 + Ink.tint(7) }
func grouped(_ n: Int) -> Int { (n + Ink).tint(9) }
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{target: decl, caller: source}, cached)
		pos := swiftAt(decl, "tint")
		for _, marker := range []string{"tint(1)", "tint(3)", "tint(5)"} {
			if got := idx.Definition(caller, swiftAt(source, marker)); len(got) != 1 || got[0].URI != target || got[0].Range.Start != pos {
				t.Errorf("cached=%t %s: %v", cached, marker, got)
			}
		}
		for _, marker := range []string{"tint(7)", "tint(9)"} {
			if got := idx.Definition(caller, swiftAt(source, marker)); len(got) != 0 {
				t.Errorf("cached=%t unsafe receiver %s: %v", cached, marker, got)
			}
		}
		if got := idx.References(t.Context(), target, pos, false); len(got) != 3 {
			t.Errorf("cached=%t references: %v", cached, got)
		}
	}
}
