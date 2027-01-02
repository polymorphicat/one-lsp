package server

import (
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func rejectExportRename(t *testing.T, s *session, p params) {
	t.Helper()
	got, failure := s.query(request{Method: "textDocument/rename"}, p)
	if got != nil || failure == nil || failure.Code != -32803 {
		t.Fatalf("rename to %q at %+v returned %+v, error %+v", p.NewName, p.Position, got, failure)
	}
}

// All occurrences in the caller and target must change, including explicit
// imports. A same-named declaration in a separate module or script must stay put.
func TestGuardedExportRename(t *testing.T) {
	for _, tc := range []struct {
		file, declaration, caller, source string
		old, next, reserved, extra        string
	}{
		{"lib/ink.rb", "module Ink\n  def self.tint(n)\n    n + 1\n  end\nend",
			"canvas.rb", "require_relative 'lib/ink'\nputs \"🎨\", Ink.tint(2), Ink.tint(4)",
			"tint", "recolor", "class", "Ink.public_send(:§, 3)"},
		{"lib/ink.r", "tone.mix <- function(n) n + 1",
			"canvas.R", "source('lib/ink.r')\nresult <- tone.mix(2) + tone.mix(4)\ntone <- function(x) x\ntone(structure(3, class='mix'))",
			"tone.mix", "blend.hue", "while", "get('§')(3)"},
		{"lib/ink.r", "mpg <- function(n) n + 1",
			"canvas.R", "source('lib/ink.r')\nresult <- mpg(2)\ncolumn <- evalq(hp, mtcars)",
			"mpg", "fuelAverage", "while", "get('§')(3)"},
		{"Sources/Ink/Color.swift", "public func tint(_ n: Int) -> Int { n + 1 }",
			"Sources/App/Canvas.swift", "import Ink\nfunc paint() -> Int { Ink.tint(2) + Ink.tint(4) }",
			"tint", "recolor", "struct", "// §"},
		{"schema.sql", "CREATE TABLE art.hues (code INTEGER);",
			"report.sql", "SELECT a.code FROM art.hues AS a;",
			"hues", "pigments", "SeLeCt", "UPDATE art.§ SET code = 3;"},
		{"lib/ink.ps1", "function Set-Tone($n) { $n + 1 }",
			"canvas.ps1", ". \"$PSScriptRoot/lib/ink.ps1\"\nSet-Tone 2",
			"Set-Tone", "Mix-Color", "WhIlE", "& '§' 3"},
		{"lib/Art/Ink.pm", "package Art::Ink;\nsub tint { return 4; }\n1;",
			"canvas.pl", "use Art::Ink;\nmy $v = Art::Ink::tint();",
			"tint", "recolor", "while", "# §"},
		{"lib/ink.ex", "defmodule Ink do\n  def tint(n), do: n + 1\nend",
			"canvas.exs", "IO.puts(Ink.tint(2))",
			"tint", "recolor", "when", "apply(Ink, :§, [3])"},
		{"Ink.hs", "module Ink where\ntint n = n + 1",
			"Main.hs", "module Main where\nimport Ink (tint)\nmain = print (tint 2 + tint 4)",
			"tint", "recolor", "case", "other = Unknown.§ 3"},
		{"lib/ink.jl", "module Ink\nfunction tint(n)\n    n + 1\nend\n@eval 2abs(4)\nsample = raw\"2abs(4)\"\nend",
			"canvas.jl", "include(\"lib/ink.jl\")\nresult = Ink.tint(2)",
			"tint", "recolor", "while", "getfield(Ink, :§)(3)"},
		{"src/art/ink.clj", "(ns art.ink)\n(defn tint [n] (inc n))",
			"src/art/canvas.clj", "(ns art.canvas (:require [art.ink :refer [tint]]))\n(def result (tint 2))\n(defmacro literal [x] (list 'quote x))\n(def shade (literal red))",
			"tint", "recolor", "if", "(def other '§)"},
	} {
		lang := sourceLanguage(tc.file)
		t.Run(lang+"/"+tc.old, func(t *testing.T) {
			s, caller := outlineSession(t, tc.caller, false)
			s.ctx, s.versionedEdits = t.Context(), true
			root := strings.TrimSuffix(caller, tc.caller)
			target := root + tc.file
			spare := strings.NewReplacer("Ink", "Spare", "ink", "spare", "schema.sql", "spare.sql", "art.hues", "spare.hues")
			s.changeDocument("textDocument/didOpen", params{Document: document{
				URI: root + spare.Replace(tc.file), Version: 1, Text: spare.Replace(tc.declaration) + "\n",
			}})
			occurrences := regexp.MustCompile(regexp.QuoteMeta(tc.old))
			change := func(uri string, version int, text string) {
				p := params{Document: document{URI: uri, Version: version}}
				p.Changes = []struct {
					Text string `json:"text"`
				}{{Text: text + "\n"}}
				s.changeDocument("textDocument/didChange", p)
			}
			var edits []any
			var sites []params
			for _, doc := range []document{
				{URI: caller, Version: 5, Text: tc.source},
				{URI: target, Version: 9, Text: tc.declaration},
			} {
				s.changeDocument("textDocument/didOpen", params{Document: document{URI: doc.URI, Version: 1}})
				change(doc.URI, doc.Version, doc.Text)
				pos := syntax.Positions([]byte(doc.Text))
				var spans []protocol.TextEdit
				for _, match := range occurrences.FindAllStringIndex(doc.Text, -1) {
					span := protocol.Range{Start: pos(match[0]), End: pos(match[1])}
					spans = append(spans, protocol.TextEdit{Range: span, NewText: tc.next})
				}
				edits = append(edits, obj{"textDocument": obj{"uri": doc.URI, "version": &doc.Version}, "edits": spans})
				sites = append(sites, params{Document: document{URI: doc.URI}, Position: spans[len(spans)-1].Range.Start})
			}
			if caller > target {
				slices.Reverse(edits)
			}
			for _, p := range sites {
				got, failure := s.query(request{Method: "textDocument/prepareRename"}, p)
				end := p.Position
				end.Character += uint32(len(tc.old))
				want := obj{"placeholder": tc.old, "range": protocol.Range{Start: p.Position, End: end}}
				if failure != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("prepare at %s: got %+v, error %+v, want %+v", p.Document.URI, got, failure, want)
				}
				p.NewName = tc.next
				got, failure = s.query(request{Method: "textDocument/rename"}, p)
				if failure != nil || !reflect.DeepEqual(got, obj{"documentChanges": edits}) {
					t.Fatalf("rename at %s: got %+v, error %+v, want %+v", p.Document.URI, got, failure, edits)
				}
				// These names can change lookup even without a visible declaration.
				// Respect the implicit Prelude, PowerShell aliases and Perl's use hook.
				if name := map[string]string{"haskell": "id", "powershell": "gci", "perl": "import"}[lang]; name != "" {
					p.NewName = name
					rejectExportRename(t, s, p)
				}
			}
			p := sites[0]
			for _, invalid := range []string{tc.reserved, "_draft", "2bad", "café", "a b"} {
				p.NewName = invalid
				rejectExportRename(t, s, p)
			}
			p = sites[1]
			p.NewName = tc.next
			extra := root + "other" + filepath.Ext(tc.caller)
			if lang == "swift" {
				extra = root + "Sources/Ink/Other.swift"
			}
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: extra, Version: 1}})
			// Each variant keeps the declaration and direct call at their original
			// positions. An invalid parse must not count as detecting the hazard.
			blocked := func(uri string, version int, control string, variants ...string) {
				t.Helper()
				for i, variant := range variants {
					change(uri, version+i, variant)
					if s.syntax.Partial(uri) || s.manifest.files[filePath(uri)] != protocol.Parsed {
						t.Fatalf("invalid regression fixture: %s", variant)
					}
					for _, site := range sites {
						site.NewName = tc.next
						rejectExportRename(t, s, site)
					}
				}
				change(uri, version+len(variants), control)
				if got, failure := s.query(request{Method: "textDocument/rename"}, p); failure != nil || got == nil {
					t.Fatalf("rename after restoring %s: got %+v, error %+v", uri, got, failure)
				}
			}
			switch lang {
			case "r":
				if tc.old == "mpg" {
					// evalq reads a data column, even though the function is in scope.
					blocked(caller, 6, tc.source, strings.Replace(tc.source, "evalq(hp,", "evalq(mpg,", 1))
				} else {
					// S3 can call tone.mix without spelling the method at the dispatch site.
					blocked(caller, 6, tc.source, strings.Replace(tc.source, "function(x) x", "function(x) UseMethod('tone')", 1))
				}
			case "julia":
				// A numeric coefficient is a separate token. Neither macro syntax
				// nor a raw string proves which binding an occurrence denotes.
				blocked(target, 10, tc.declaration,
					strings.Replace(tc.declaration, "@eval 2abs", "@eval 2tint", 1),
					strings.Replace(tc.declaration, `raw"2abs`, `raw"2tint`, 1))
			case "clojure":
				// The macro quotes its argument. Only the direct call and :refer
				// in the control are verified uses of the imported var.
				blocked(caller, 6, tc.source, strings.Replace(tc.source, "(literal red)", "(literal tint)", 1))
			case "swift":
				// The spare target above is unrelated. A sibling in Ink can overload tint.
				blocked(extra, 2, "public func shade(_ s: String) -> String { s }",
					"public func tint(_ s: String) -> String { s }")
			case "sql", "powershell":
				blocked(caller, 6, tc.source, strings.ReplaceAll(tc.source, tc.old, strings.ToUpper(tc.old)))
				if lang == "sql" {
					// A quoted schema may identify the same owner in the active dialect.
					blocked(extra, 2, "CREATE TABLE archive.hues (code INTEGER);",
						`CREATE TABLE "art".hues (code INTEGER);`)
				}
			}
			// Unverified uses of either name block even a declaration-side request.
			for i, name := range []string{tc.old, tc.next} {
				change(extra, 4+i, strings.ReplaceAll(tc.extra, "§", name))
				rejectExportRename(t, s, p)
			}
			change(extra, 6, "(")
			rejectExportRename(t, s, p)
		})
	}
}

func TestGuardedExportRenameUnsupported(t *testing.T) {
	for _, tc := range []struct{ file, marked string }{
		{"ink.rb", "class Ink; def §tint(n); n; end; end"},
		{"ink.R", "§tint <- 2"},
		{"Ink.swift", "private func §tint() -> Int { 2 }"},
		{"schema.sql", "CREATE TABLE §hues (code INTEGER);"},
		{"schema.sql", `CREATE TABLE "art".§hues (code INTEGER);`},
		{"ink.ps1", "$§tint = 2"},
		// Modules may export names implicitly. Only script functions are supported.
		{"lib/ink.psm1", "function §Set-Tone($n) { $n + 1 }"},
		{"ink.pl", "my sub §tint { return 2; }"},
		{"ink.ex", "defmodule Ink do\n  defp §tint(n), do: n\nend"},
		{"Ink.hs", "module Ink (paint) where\n§tint n = n\npaint n = tint n"},
		{"ink.jl", "§tint(n) = n + 1"},
		{"ink.clj", "(ns art.ink)\n(defn- §tint [n] n)"},
	} {
		t.Run(sourceLanguage(tc.file), func(t *testing.T) {
			s, uri := outlineSession(t, tc.file, false)
			s.ctx = t.Context()
			before, after, _ := strings.Cut(tc.marked, "§")
			doc := document{URI: uri, Version: 1, Text: before + after + "\n"}
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(len(before))}
			if got, failure := s.query(request{Method: "textDocument/prepareRename"}, p); got != nil || failure != nil {
				t.Fatalf("prepared unsupported declaration: %+v, error %+v", got, failure)
			}
			p.NewName = "recolor"
			if sourceLanguage(tc.file) == "powershell" {
				p.NewName = "Mix-Color"
			}
			rejectExportRename(t, s, p)
		})
	}
}
