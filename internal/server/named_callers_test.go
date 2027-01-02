package server

import (
	"fmt"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestNamedReferencesSkipComment(t *testing.T) {
	q := newLexicalDemandTest(t)
	path := q.path("lib/Ink.pm")
	q.add(path, "# draw here\n")
	for i := range 40 {
		q.add(q.path(fmt.Sprintf("t/case%d.t", i)), "# draw\n")
	}
	at := protocol.Position{Character: 3}
	check := func() {
		t.Helper()
		if got := q.syntax.References(t.Context(), fileURI(path), at, true); len(got) != 0 {
			t.Fatalf("comment references %v", got)
		}
		if q.loaded != 1 || len(q.peeks) != 0 || q.lastSearch != nil {
			t.Fatalf("comment expanded a caller search: loaded=%d peeks=%d", q.loaded, len(q.peeks))
		}
	}
	q.lexicalCallers("textDocument/references", path, at)
	check()

	// Recovery elsewhere in the document does not add a reference here.
	q.apply(path, "# draw here\nsub unfinished {\n")
	if !q.syntax.Partial(fileURI(path)) {
		t.Fatal("expected a recovered tree")
	}
	q.mark(path, protocol.Partial)
	q.prepareSnapshot("textDocument/references", path, at)
	check()

	// The explicit coverage API must still inspect every related file.
	q.prepareSnapshot("oneLsp/referencesWithCoverage", path, at)
	if q.loaded != 41 {
		t.Fatalf("coverage loaded %d files, want 41", q.loaded)
	}
}

func TestNamedReferencesAfterCommentEdit(t *testing.T) {
	q := newLexicalDemandTest(t)
	path, lib := q.path("t/draw.t"), q.path("lib/Ink/Pen.pm")
	const call = "use Ink::Pen;\nInk::Pen::draw();\n"
	q.add(path, "# use Ink::Pen;\n#         draw();\n")
	q.add(lib, "package Ink::Pen; sub draw { 7 } 1;\n")
	other := q.path("other.pl")
	q.add(other, call)
	for i := range 40 {
		q.add(q.path(fmt.Sprintf("t/noise%d.t", i)), "1;\n")
	}
	at := protocol.Position{Line: 1, Character: 11}
	q.prepareSnapshot("textDocument/references", path, at)
	if q.loaded != 1 {
		t.Fatalf("comment loaded %d files", q.loaded)
	}

	// The same position now has an import reference whose definition is cold.
	q.apply(path, call)
	q.prepareSnapshot("textDocument/references", path, at)
	refs := q.syntax.References(t.Context(), fileURI(path), at, false)
	start := protocol.Position{Line: 1, Character: 10}
	if len(refs) != 2 || q.pending(lib) || refs[0].URI != fileURI(other) || refs[1].URI != fileURI(path) ||
		refs[0].Range.Start != start || refs[1].Range.Start != start {
		t.Fatalf("missing imported callers after edit: %v", refs)
	}

	q.apply(path, "my $tiny = 1;\nprint $tiny;\n")
	local := protocol.Position{Character: 5}
	if q.namedReferences(path, local) {
		t.Fatal("a local binding with no search spelling was treated as a miss")
	}
	if refs := q.syntax.References(t.Context(), fileURI(path), local, false); len(refs) != 1 || refs[0].Range.Start != (protocol.Position{Line: 1, Character: 6}) {
		t.Fatalf("local references %v", refs)
	}
}

func TestNamedReferencesRequireCurrentIndex(t *testing.T) {
	q := newLexicalDemandTest(t)
	path := q.path("lib/Ink.pm")
	q.mark(path, protocol.Parsed)
	if q.namedReferences(path, protocol.Position{}) {
		t.Fatal("missing index treated as a proven miss")
	}
	q.apply(path, "# old buffer\n")
	q.read = func(string) {} // No fresh input available.
	for _, state := range []protocol.ParseState{"", protocol.Failed, protocol.Excluded} {
		q.mark(path, state)
		if q.namedReferences(path, protocol.Position{}) {
			t.Fatalf("stale index accepted in state %q", state)
		}
	}
}
