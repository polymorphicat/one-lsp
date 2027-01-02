package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRBindings(t *testing.T) {
	const uri = "file:///demo/analysis.R"
	for _, tc := range []struct{ title, marked string }{
		{"function", "¤adjust <- function(x) x + 1; §adjust(3)"},
		{"right assignment", "2 -> ¤value; §value"},
		{"equals assignment", "¤adjust = function(x) x; §adjust(3)"},
		{"lambda", "adjust <- \\(¤x) §x + 1"},
		{"dotted name", "¤score.one <- function(x) x; §score.one(4)"},
		{"quoted identifier", "¤\x60score one\x60 <- 1; §\x60score one\x60"},
		{"recursive call", "¤countdown <- function(n) if (n > 0) §countdown(n - 1)"},
		{"recursive replacement", "f <- function() 0; ¤f <- function(n) if (n > 0) §f(n - 1)"},
		{"delayed call", "invoke <- function(x) §helper(x); ¤helper <- function(x) x"},
		{"replaced between calls", "x <- 1; f <- function() §x; f(); x <- 2; f()"},
		{"replaced in outer function", "f <- function() { x <- 1; g <- function() §x; x <- 2; g() }"},
		{"replaced conditionally", "x <- 1; f <- function() §x; if (flag) x <- 2; f()"},
		{"branch sees formal", "x <- 1; f <- function(¤x) if (ok) §x; x <- 2"},
		{"forward top-level call", "§helper(1); helper <- function(x) x"},
		{"parameter shadows outer", "x <- 1; f <- function(¤x) { §x }"},
		{"parameter callback", "f <- function(¤cb, x) §cb(x)"},
		{"default sees later formal", "x <- 1; f <- function(y = §x, ¤x = 2) y"},
		{"initializer sees outer", "¤x <- 1; f <- function() { x <- §x + 1; x }"},
		{"later use sees local", "x <- 1; f <- function() { ¤x <- x + 1; §x }"},
		{"braces share environment", "f <- function(x) { { ¤out <- x }; §out }"},
		{"nested closure", "f <- function(¤x) { g <- function(y) §x + y; g(3) }"},
		{"separate functions", "f <- function(x) x; g <- function() §x"},
		{"loop binding", "f <- function(xs) for (¤x in xs) print(§x)"},
		{"uncertain write", "x <- 2; if (flag) x <- 1; §x"},
		{"independent branches", "if (flag) { x <- 1 } else { §x }"},
		{"named value", "¤x <- 1; list(x = §x)"},
		{"named label", "x <- 1; list(§x = 3)"},
		{"member", "x <- 1; data$§x"},
		{"slot", "x <- 1; data@§x"},
		{"object", "¤data <- list(x = 1); §data$x"},
		{"index", "¤i <- 1; xs[[§i]]"},
		{"qualified", "parse <- function() 0; utils::§parse()"},
		{"string", "x <- 1; print('§x')"},
		{"comment", "x <- 1 # §x"},
		{"quoted expression", "x <- 1; quote(§x)"},
		{"formula", "x <- 1; y ~ §x"},
		{"data mask", "x <- 1; with(df, §x)"},
		{"package", "stats <- 1; library(§stats)"},
		{"nonlocal write", "x <- 1; f <- function() { §x <<- 2 }"},
		{"scalar as call", "x <- 1; §x()"},
		{"utf16", "label <- '🖊'; ¤colour <- label; print(§colour)"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			idx := New("/demo")
			clean := strings.NewReplacer("§", "", "¤", "").Replace
			if err := idx.Update(uri, []byte(clean(tc.marked))); err != nil {
				t.Fatal(err)
			}
			if idx.Partial(uri) {
				t.Fatalf("unexpected syntax errors: %v", idx.Problems(uri))
			}
			before, _, _ := strings.Cut(tc.marked, "§")
			at := renamePosition(clean(before))
			got := idx.Definition(uri, at)
			head, _, positive := strings.Cut(tc.marked, "¤")
			if !positive {
				if len(got) != 0 {
					t.Fatalf("unexpected target %v", got)
				}
				return
			}
			want := renamePosition(clean(head))
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("want %v, got %v", want, got)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(loc protocol.Location) bool { return loc.URI == uri && loc.Range.Start == at }) {
				t.Fatalf("missing use at %v in %v", at, refs)
			}
		})
	}
}

func TestRStaticSources(t *testing.T) {
	const root = "file:///demo/"
	idx := New(protocol.FilePath(root), protocol.FilePath("file:///external/"))
	for name, src := range map[string]string{
		"lib.R":         "adjust <- function(x) x + 1\nscale <- 4",
		"other.r":       "adjust <- function(x) x / 2",
		"noise.R":       "adjust <- function(x) -x\ninvert <- function(x) 1 / x",
		"chain.R":       "source('lib.R')",
		"cycle.R":       "source('cycle.R')",
		"scalar.R":      "adjust <- 1",
		"scripts/lib.R": "adjust <- function(x) 0",
	} {
		if err := idx.Update(root+name, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	if err := idx.Update("file:///external/other.r", []byte("adjust <- function(x) x")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ src, want string }{
		{"source('lib.R'); §adjust(1)", "lib.R"},
		{"source(file = \"./lib.R\"); §adjust(1)", "lib.R"},
		{"source('lib.R'); §scale", "lib.R"},
		{"source('lib.R'); §scale()", ""},
		{"source('lib.R'); f <- function(x) §adjust(x)", "lib.R"},
		{"f <- function(x) §adjust(x); source('lib.R'); f(1)", "lib.R"},
		{"source('lib.R'); f <- function(x) §adjust(x); f(1); source('other.r'); f(1)", ""},
		{"source('lib.R'); §adjust(1); source('other.r')", "lib.R"},
		{"source('lib.R'); source('other.r'); §adjust(1)", "other.r"},
		{"source('lib.R'); source('other.r'); source('lib.R'); §adjust(1)", "lib.R"},
		{"source('chain.R'); §adjust(1)", "lib.R"},
		{"source('lib.R'); source('cycle.R'); §adjust(1)", ""},
		{"source('lib.R'); source('scalar.R'); §adjust(1)", ""},
		{"source('lib.R'); source('missing.R'); §adjust(1)", ""},
		{"source('lib.R'); source(path); §adjust(1)", ""},
		{"source('lib.R'); §invert(1)", ""},
		{"§adjust(1); source('lib.R')", ""},
		{"adjust <- function(x) 0; source('lib.R'); §adjust(1)", "lib.R"},
		{"source('lib.R'); adjust <- function(x) 0; §adjust(1)", "main.R"},
		{"source('lib.R'); f <- function() { adjust <- 1; §adjust(1) }", ""},
		{"source <- function(file) file; source('lib.R'); §adjust(1)", ""},
		{"source <- function(file) file; base::source('lib.R'); §adjust(1)", "lib.R"},
		{"source('../external/other.r'); §adjust(1)", ""},
		{"source('/demo/lib.R'); §adjust(1)", ""},
		{"source('lib.R', local = new.env()); §adjust(1)", ""},
		{"source(file.path('lib.R')); §adjust(1)", ""},
		{"setwd('scripts'); source('lib.R'); §adjust(1)", ""},
		{"if (ok) source('lib.R'); §adjust(1)", ""},
		{"f <- function() source('lib.R'); §adjust(1)", ""},
		{"other::source('lib.R'); §adjust(1)", ""},
		{"§adjust(1)", ""},
	} {
		before, after, _ := strings.Cut(tc.src, "§")
		if err := idx.Update(root+"main.R", []byte(before+after)); err != nil {
			t.Fatal(err)
		}
		if idx.Partial(root + "main.R") {
			t.Fatalf("%q: %v", tc.src, idx.Problems(root+"main.R"))
		}
		got := idx.Definition(root+"main.R", renamePosition(before))
		if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || got[0].URI != root+tc.want) {
			t.Errorf("%q: want %q, got %v", tc.src, tc.want, got)
		}
	}
	if err := idx.Update(root+"scripts/main.r", []byte("source('lib.R')\nadjust(1)")); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(root+"scripts/main.r", protocol.Position{Line: 1}); len(got) != 0 {
		t.Fatalf("guessed working directory: %v", got)
	}
}

func TestRSourceReferencesAndEdits(t *testing.T) {
	const root = "file:///demo/"
	const lib, main = root + "calc.R", root + "app.R"
	idx := New(protocol.FilePath(root))
	put := func(uri, src string) {
		t.Helper()
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	put(lib, "adjust <- function(x) x + 2")
	put(root+"noise.R", "adjust <- function(x) -x")
	put(main, "source('calc.R')\nadjust(1)\nfn <- adjust\nf <- function(adjust) adjust(1)\nlist(adjust = 1)\nsource('noise.R')\nadjust(2)")
	at := protocol.Position{Line: 1}
	path := protocol.FilePath(main)
	if deps := idx.Dependencies(path, idx.knownModule); !slices.Equal(deps, []string{protocol.FilePath(lib), protocol.FilePath(root + "noise.R")}) {
		t.Fatalf("sources: %v", deps)
	}
	if got := idx.Definition(main, protocol.Position{Character: 9}); len(got) != 1 || got[0].URI != lib || got[0].Range != (protocol.Range{}) {
		t.Fatalf("source file: %v", got)
	}
	if !idx.UsesInclude(path, "adjust") || idx.LookupName(path, at) != "adjust" {
		t.Fatal("missing cold caller evidence")
	}
	if got := idx.RImplementation(main, at); len(got) != 1 || got[0].URI != lib {
		t.Fatalf("function implementation: %v", got)
	}
	if got := idx.RImplementation(main, protocol.Position{Line: 2}); len(got) != 0 {
		t.Fatalf("unverified alias implementation: %v", got)
	}
	refs := idx.References(t.Context(), lib, protocol.Position{}, false)
	if len(refs) != 2 || refs[0].URI != main || refs[0].Range.Start != at ||
		refs[1].URI != main || refs[1].Range.Start != (protocol.Position{Line: 2, Character: 6}) {
		t.Fatalf("wrong reference set: %v", refs)
	}
	put(lib, "different <- function(x) 0")
	if got := idx.Definition(main, at); len(got) != 0 {
		t.Fatalf("stale source after edit: %v", got)
	}
	put(lib, "\nadjust <- function(x) x + 2")
	if got := idx.Definition(main, at); len(got) != 1 || got[0].URI != lib || got[0].Range.Start.Line != 1 {
		t.Fatalf("restored declaration: %v", got)
	}
	idx.Remove(lib)
	if got := idx.Definition(main, at); len(got) != 0 {
		t.Fatalf("stale source after removal: %v", got)
	}
}

func TestRGrammarSuffixes(t *testing.T) {
	for _, file := range []string{"fit.R", "fit.r"} {
		if Language(file) != "r" || Family(file) != "r" || Grammar(file) == nil {
			t.Fatalf("missing R grammar for %s", file)
		}
	}
	idx := New()
	const uri = "file:///demo/fit.R"
	if err := idx.Update(uri, []byte("fit <- function(x) {")); err != nil {
		t.Fatal(err)
	}
	if !idx.Partial(uri) || len(idx.Problems(uri)) == 0 {
		t.Fatal("incomplete function should produce syntax diagnostics")
	}
}
