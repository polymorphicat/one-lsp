package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestPerlCompletionLoadOrder(t *testing.T) {
	const uri = "file:///src/run.pl"
	idx := namespaceProject(t, map[string]string{uri: "1;", "file:///src/lib/Ink/Pen.pm": perlPen}, false)
	for _, tc := range []struct{ code, want string }{
		{"Ink::Pen::dr§(); require Ink::Pen;", ""},
		{"Ink::Pen->dr§(); require Ink::Pen;", ""},
		{"require Ink::Pen; Ink::Pen::dr§();", "draw"},
		{"require Ink::Pen; Ink::Pen->dr§();", "draw"},
		{"package Ink::Pen; Ink::Pen::dr§(); sub draw {}", "draw"},
	} {
		head, tail, _ := strings.Cut(tc.code, "§")
		var labels []string
		for _, item := range idx.Complete(uri, head+tail, renamePosition(head)) {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, strings.Fields(tc.want)) {
			t.Errorf("%s: got %v, want %s", tc.code, labels, tc.want)
		}
	}
}

func TestSwiftSelfCompletion(t *testing.T) {
	const uri = "file:///src/Pen.swift"
	idx := namespaceProject(t, map[string]string{uri: "struct Pen {}"}, false)
	for _, tc := range []struct{ code, want string }{
		{"struct Pen { let shade: Int; static let shared = 0; func draw(shadow: Int) { self.sh§ } }", "shade"},
		{"struct Pen { let shade: Int; static let shared = 0; static func draw() { self.sh§ } }", "shared"},
		{"struct Pen { func draw() { self.§ }\n func mix() {}\n let size: Int }", "draw mix size"},
		{"struct Pen { let shade: Int; func draw(other: Any) { other.sh§ } }", ""},
		{"struct Pen { let shade: Int; func draw() { /* self.sh§ */ } }", ""},
	} {
		head, tail, _ := strings.Cut(tc.code, "§")
		var labels []string
		for _, item := range idx.Complete(uri, head+tail, renamePosition(head)) {
			labels = append(labels, item.Label)
		}
		if !slices.Equal(labels, strings.Fields(tc.want)) {
			t.Errorf("%s: got %v, want %s", tc.code, labels, tc.want)
		}
	}
}

func TestScopedNameCompletion(t *testing.T) {
	const table = "CREATE TABLE paint (Shade INT, size INT, \"Spaced Name\" TEXT); "
	for _, tc := range []struct{ path, source, replace, want string }{
		{"draw.R", "draw <- function(ink.color, color) { ink.c§ }", "ink.c", "ink.color"},
		{"draw.R", "ink.color <- 2; print('🎨', ink.§old)", "ink.old", "ink.color"},
		{"draw.R", "ink.color <- 2; ink.call <- function() 1; ink.c§()", "ink.c", "ink.call"},
		{"draw.R", "ink.color <- 1; ink.§; ink.later <- 2", "ink.", "ink.color"},
		{"draw.R", "ink.color <- 1; source(path); ink.c§", "", ""},
		{"draw.R", "ink.color <- 1; data$ink.c§", "", ""},
		{"draw.R", "ink.color <- 1; quote(ink.c§)", "", ""},
		{"draw.R", "`ink color` <- 1; ink§", "", ""},
		{"draw.clj", "(let [paint-ink! 1 ink 2] [\"🎨\" paint-i§nk])", "paint-ink", "paint-ink!"},
		{"draw.clj", "(defn paint-now? [] 1) (paint-§) (def paint-later 2)", "paint-", "paint-now?"},
		{"draw.clj", "(let [paint-ink 1] (let [paint-ink 2] paint-§))", "paint-", "paint-ink"},
		{"draw.clj", "(let [paint-one 1 paint-two paint-§] paint-two)", "paint-", "paint-one"},
		{"draw.clj", "(def paint-color 1) '(paint-c§)", "", ""},
		{"draw.clj", "(def paint-color 1) (foreign/paint-c§)", "", ""},
		{"draw.clj", "(def paint-color 1) :paint-c§", "", ""},
		{"Ink.hs", "draw shade'blue = shade'§", "shade'", "shade'blue"},
		{"Ink.hs", "import Paint\ndraw shadow = sh§", "sh", "shadow"},
		{"Ink.hs", "import Paint (shade', shaded)\ndraw = sh§", "sh", "shade' shaded"},
		{"Ink.hs", "import qualified Paint as P (shade')\ndraw = P.§", "", "shade'"},
		{"Ink.hs", "import qualified Paint as P (shade')\ndraw = sh§", "", ""},
		{"Ink.hs", "import Paint hiding (shade)\ndraw = sh§", "", ""},
		{"Ink.hs", "import A (shade)\nimport B (shade)\ndraw = sh§", "", ""},
		{"draw.sql", table + "SELECT * FROM PA§;", "PA", "paint"},
		{"draw.sql", table + "SELECT /* 🎨 */ p.§ FROM paint p;", "", "Shade size"},
		{"draw.sql", table + "SELECT p.sH§ort FROM paint AS p;", "sHort", "Shade"},
		{"draw.sql", table + "SELECT p.sh§ FROM paint p JOIN other o ON p.size = o.size;", "sh", "Shade"},
		{"draw.sql", "WITH inks AS (SELECT 1 AS hue) SELECT i.h§ FROM inks AS i;", "h", "hue"},
		{"draw.sql", table + "SELECT sh§ FROM paint p JOIN other o ON p.size = o.size;", "", ""},
		{"draw.sql", table + "SELECT paint.sh§ FROM paint AS p;", "", ""},
		{"draw.sql", table + "SELECT p.sh§ FROM paint p JOIN paint p ON 1 = 1;", "", ""},
		{"draw.sql", table + "SELECT 'p.sh§' FROM paint p;", "", ""},
		{"draw.sql", table + "DROP TABLE paint; SELECT sh§ FROM paint;", "", ""},
		{"draw.sql", table + "SELECT p.sh§ FROM other.paint p;", "", ""},
		{"draw.sql", table + "SELECT \"sh§\" FROM paint;", "", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			const root = "file:///src/"
			uri := root + tc.path
			idx := New(protocol.FilePath(root))
			if err := idx.Update(uri, []byte("")); err != nil {
				t.Fatal(err)
			}
			before := idx.DiskFile(uri)
			head, tail, _ := strings.Cut(tc.source, "§")
			text, at := head+tail, renamePosition(head)
			var labels []string
			for _, item := range idx.Complete(uri, text, at) {
				labels = append(labels, item.Label)
				e := item.TextEdit
				if e == nil || e.NewText != item.Label {
					t.Fatalf("%s: missing token edit for %+v", tc.source, item)
				}
				a, startOK := protocol.Offset(text, e.Range.Start)
				b, endOK := protocol.Offset(text, e.Range.End)
				if !startOK || !endOK || a > len(head) || b < len(head) || text[a:b] != tc.replace {
					t.Fatalf("%s: wrong edit %+v, want replacement of %q", tc.source, e, tc.replace)
				}
			}
			if !slices.Equal(labels, strings.Fields(tc.want)) || idx.DiskFile(uri) != before {
				t.Errorf("%s: got %q, want %q without changing the index", tc.source, labels, tc.want)
			}
		})
	}
}
