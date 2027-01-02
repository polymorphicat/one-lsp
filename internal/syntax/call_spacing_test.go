package syntax_test

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestCallSpacing(t *testing.T) {
	for _, tc := range []struct{ path, dirty, clean string }{
		{"Main.hs", "module Main where\nimport Units (scale)\nmain = print (scale    7)\n",
			"module Main where\nimport Units (scale)\nmain = print (scale 7)\n"},
		{"Units.hs", "convert n = Units.scale   n -- scale    7\n", "convert n = Units.scale n -- scale    7\n"},
		{"Types.hs", "type Wrapped a = Maybe    a\nx = scale {- note -}    7\ny = scale\n    7\n", ""},
		{"Data.hs", "x = [| scale    7 |]\ny = scale    \"scale    7\"\nz = scale    a    b\n", ""},
		{"Layout.hs", "f n = scale    n + let y = 1\n                       z = 2\n                   in y + z\n", ""},
		{"Broken.hs", "f = scale    7\nbad = (\n", ""},
		{"caller.clj", "(def reading (scale    7))\n(defn convert [n] (scale\t n))\n",
			"(def reading (scale 7))\n(defn convert [n] (scale n))\n"},
		{"main.clj", "(show    \"🎨 scale    7\") (scale    9) ; (scale    7)\r\n",
			"(show    \"🎨 scale    7\") (scale 9) ; (scale    7)\r\n"},
		{"data.clj", "'(scale    7) #_(scale    7) (quote (scale    7)) (comment (scale    7))\n", ""},
		{"reader.cljc", "#?(:clj (scale    7) :cljs nil) #\"(scale    7)\" (scale    ^Number n)\n", ""},
		{"separators.clj", "(scale,    7)\n(scale\n    7)\n(scale    1    2)\n[scale    7]\n", ""},
		{"broken.clj", "(scale    7) (\n", ""},
		{"caller.ps1", ". \"$PSScriptRoot/lib/units.ps1\"\nConvert-Reading    7\n",
			". \"$PSScriptRoot/lib/units.ps1\"\nConvert-Reading 7\n"},
		{"units.psm1", "function Show($n) { Convert-Reading    $n }\n", "function Show($n) { Convert-Reading $n }\n"},
		{"output.ps1", "\"🎨 Convert-Reading    7\"; Convert-Reading    9\r\n# Convert-Reading    7\r\n",
			"\"🎨 Convert-Reading    7\"; Convert-Reading 9\r\n# Convert-Reading    7\r\n"},
		{"arguments.ps1", "Show    @args\nShow    1,2\nShow    1   2\nShow    -n   7\nShow    'a   b'\n", ""},
		{"commands.ps1", "Show    7 > out\n& Show    7\ntool.exe    7\nShow    --%   7    2\n", ""},
		{"continuation.ps1", "Show  <# note #>   7\nShow   `\n    7\n", ""},
		{"broken.ps1", "Show    7\nif (\n", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			grammar := lexical.Grammar(tc.path)
			if grammar == nil {
				t.Fatal("missing grammar")
			}
			format := func(text string) []protocol.TextEdit {
				return syntax.Format([]byte(text), grammar, lexical.Language(tc.path), syntax.FormatOptions{})
			}
			want := tc.clean
			if want == "" {
				want = tc.dirty
			}
			got := tc.dirty
			edits := format(got)
			limit := len(got)
			for i := len(edits) - 1; i >= 0; i-- {
				e := edits[i]
				start, ok := protocol.Offset(tc.dirty, e.Range.Start)
				end, valid := protocol.Offset(tc.dirty, e.Range.End)
				if !ok || !valid || start >= end || end > limit || e.NewText != " " ||
					strings.Trim(tc.dirty[start:end], " \t") != "" {
					t.Fatalf("invalid spacing edit %+v", e)
				}
				got = got[:start] + e.NewText + got[end:]
				limit = start
			}
			if got != want || len(format(got)) != 0 {
				t.Fatalf("got %q, want stable %q", got, want)
			}
		})
	}
}
