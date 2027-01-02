package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A constructor in a required file may return an unrelated class. Recheck
// the reachable files at lookup time, including after a dependency edit.
func TestRubyRequiredConstructorOverride(t *testing.T) {
	const caller = "file:///src/use.rb"
	const lib = "file:///src/ink.rb"
	const calls = "require_relative 'bridge'\nPen.new.draw\np = Pen.new\np.draw\n"
	const plain = "class Pen\n  def draw; 1; end\nend\n"
	const overridden = `class Pen
  def draw; 1; end
  def self.new; Brush.new; end
end
class Brush
  def draw; 2; end
end
`
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{
			caller:                     calls,
			lib:                        overridden,
			"file:///src/bridge.rb":    "require_relative 'ink'",
			"file:///src/unrelated.rb": overridden,
			"file:///other/ink.rb":     overridden,
		}, cached)
		original := idx.DiskFile(caller)
		decl := protocol.Position{Line: 1, Character: 6}
		check := func(blocked bool) {
			t.Helper()
			for _, site := range []protocol.Position{{Line: 1, Character: 8}, {Line: 3, Character: 2}} {
				for _, got := range [][]protocol.Location{
					idx.Definition(caller, site), idx.RubyImplementation(caller, site),
				} {
					if blocked {
						if len(got) != 0 {
							t.Errorf("cached=%v at %v inferred a receiver despite custom new: %v", cached, site, got)
						}
					} else if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != decl {
						t.Errorf("cached=%v at %v lost ordinary Pen#draw: %v", cached, site, got)
					}
				}
			}
			want := 2
			if blocked {
				want = 0
			}
			if refs := idx.References(t.Context(), lib, decl, false); len(refs) != want {
				t.Errorf("cached=%v blocked=%v got %v, want %d references", cached, blocked, refs, want)
			}
			if idx.DiskFile(caller) != original {
				t.Error("replacing a dependency changed the caller scan")
			}
		}
		check(true)
		for _, replacement := range []string{plain, overridden} {
			if err := idx.Update(lib, []byte(replacement)); err != nil || idx.Partial(lib) {
				t.Fatalf("replacing dependency: %v %v", err, idx.Problems(lib))
			}
			check(replacement == overridden)
		}
	}
}

func TestRubyRequiredOuterConstantAndConstructor(t *testing.T) {
	const caller = "file:///src/paint.rb"
	const outer = "file:///src/ink.rb"
	const deeper = "file:///src/other.rb"
	const code = "require_relative 'ink'\nrequire_relative 'other'\nmodule Ink\n  class Example\n    def run; Pen.new.draw; end\n  end\nend"
	const library = "module Ink\n  class Pen\n    def draw; 1; end\n  end\nend"
	const root = "class Pen; def draw; end; end"
	const closer = "module Ink; class Example; class Pen; end; end; end"
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, map[string]string{caller: code, outer: library, deeper: root}, cached)
		for _, name := range []string{"Pen", "draw"} {
			site := renamePosition(strings.Split(code, name)[0])
			target := renamePosition(strings.Split(library, name)[0])
			defs := idx.Definition(caller, site)
			if len(defs) != 1 || defs[0].URI != outer || defs[0].Range.Start != target {
				t.Errorf("wrong lookup %q: %v", name, defs)
			}
			refs := idx.References(t.Context(), outer, target, false)
			if len(refs) != 1 || refs[0].URI != caller || refs[0].Range.Start != site {
				t.Errorf("wrong references %q: %v", name, refs)
			}
		}
		if err := idx.Update(deeper, []byte(closer)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(caller, renamePosition(strings.Split(code, "draw")[0])); len(got) > 0 {
			t.Errorf("inherited an outer method for a different class: %v", got)
		}
	}
}
