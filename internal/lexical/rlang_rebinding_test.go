package lexical

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A closure evaluates a free variable at invocation. Its earlier value is
// unsafe after replacement, even if it was unique at closure creation.
func TestRDelayedGlobalReplacement(t *testing.T) {
	const caller = "file:///src/render.R"
	const early = "file:///src/early.R"
	const late = "file:///src/late.R"
	const first = "paint <- function() 1"
	const second = "paint <- function() 2"
	for _, tc := range []struct {
		name, before, after, oldFile, newFile string
	}{
		{"reassignment", first, second, caller, caller},
		{"sourced twice", "source('early.R')", "source('late.R')", early, late},
		{"source shadows local", first, "source('late.R')", caller, late},
		{"local shadows source", "source('early.R')", second, early, caller},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Join([]string{tc.before, "paint()", "render <- function() paint()", tc.after, "render()", "paint()"}, "\n")
			at := protocol.Position{Line: 2, Character: 21}
			latest := protocol.Position{}
			if tc.newFile == caller {
				latest.Line = 3
			}
			for _, cached := range []bool{false, true} {
				idx := namespaceProject(t, map[string]string{caller: text, early: first, late: second}, cached)
				for _, got := range [][]protocol.Location{
					idx.Definition(caller, at), idx.RImplementation(caller, at),
				} {
					if len(got) > 1 || len(got) == 1 && (got[0].URI != tc.newFile || got[0].Range.Start != latest) {
						t.Errorf("cached=%v delayed call selected a superseded binding: %v", cached, got)
					}
				}
				if got := idx.Definition(caller, protocol.Position{Line: 1}); len(got) != 1 || got[0].URI != tc.oldFile || got[0].Range.Start != (protocol.Position{}) {
					t.Errorf("cached=%v changed the earlier immediate call: %v", cached, got)
				}
				replacement := protocol.Position{Line: 5}
				for _, got := range [][]protocol.Location{
					idx.Definition(caller, replacement), idx.RImplementation(caller, replacement),
				} {
					if len(got) != 1 || got[0].URI != tc.newFile || got[0].Range.Start != latest {
						t.Errorf("cached=%v wrong immediate replacement target: %v", cached, got)
					}
				}
				for _, ref := range idx.References(t.Context(), tc.oldFile, protocol.Position{}, false) {
					if ref.URI == caller && (ref.Range.Start == at || ref.Range.Start == replacement) {
						t.Errorf("cached=%v attributed %v to the old binding", cached, ref)
					}
				}
			}
		})
	}
}
