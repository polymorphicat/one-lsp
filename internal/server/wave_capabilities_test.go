package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestRubyNamespaceCompletionTrigger(t *testing.T) {
	s, uri := outlineSession(t, "run.rb", false)
	const src = "module Ink; class Pen; end; end\nInk::"
	doc := document{URI: uri, Version: 1, Text: src}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	p := params{Document: doc, Position: syntax.Positions([]byte(src))(len(src))}
	p.Context.TriggerKind, p.Context.TriggerCharacter = 2, ":"
	if !slices.Contains(s.completionTriggers(), ":") || s.validCompletionTrigger(uri, protocol.Position{Line: 1, Character: 4}, ":") {
		t.Fatal("expected Ruby namespace completion only after a double colon")
	}
	result, err := s.query(request{Method: "textDocument/completion"}, p)
	if err != nil {
		t.Fatal(err)
	}
	if items := result.([]protocol.Completion); len(items) != 1 || items[0].Label != "Pen" {
		t.Fatalf("unexpected Ruby namespace completion %+v", items)
	}
}

func TestPerlMemberCompletionTriggers(t *testing.T) {
	s, uri := outlineSession(t, "run.pl", false)
	s.ctx = t.Context()
	lib := strings.TrimSuffix(uri, "run.pl") + "lib/Ink/Pen.pm"
	s.changeDocument("textDocument/didOpen", params{Document: document{
		URI: lib, Version: 1, Text: "package Ink::Pen; sub draw {} my sub hidden {} 1;",
	}})
	for _, tc := range []struct {
		code, trigger string
		valid, offer  bool
	}{
		{"use Ink::Pen; Ink::Pen::", ":", true, true},
		{"use Ink::Pen; Ink::Pen->", ">", true, true},
		{"use Ink::Pen; $object->", ">", true, false},
		{"use Ink::Pen; # Ink::Pen::", ":", true, false},
		{"use Ink::Pen; Ink::Pen:", ":", false, false},
		{"use Ink::Pen; 5 >", ">", false, false},
	} {
		doc := document{URI: uri, Version: 1, Text: tc.code}
		s.changeDocument("textDocument/didOpen", params{Document: doc})
		p := params{Document: doc, Position: syntax.Positions([]byte(tc.code))(len(tc.code))}
		p.Context.TriggerKind, p.Context.TriggerCharacter = 2, tc.trigger
		if !slices.Contains(s.completionTriggers(), tc.trigger) || s.validCompletionTrigger(uri, p.Position, tc.trigger) != tc.valid {
			t.Errorf("wrong trigger handling for %q", tc.code)
		}
		result, err := s.query(request{Method: "textDocument/completion"}, p)
		if err != nil {
			t.Fatal(err)
		}
		items := result.([]protocol.Completion)
		if tc.offer && (len(items) != 1 || items[0].Label != "draw") || !tc.offer && len(items) != 0 {
			t.Errorf("%q: unexpected suggestions %+v", tc.code, items)
		}
		s.changeDocument("textDocument/didClose", params{Document: doc})
	}
}

// Each buffer has a declaration, a use marked at the completion cursor and
// the same spelling in a comment. Exercise the editor routes on unsaved text.
func TestLexicalEditorQueries(t *testing.T) {
	for _, tc := range []struct {
		path, marked  string
		before, after string // A single formatting change, or a stable buffer.
	}{
		{"ink.rb", "def draw(shade)\n  puts( \"🎨\",sh§ade ) # shade\nend\n", "( \"🎨\",shade )", "(\"🎨\", shade)"},
		{"ink.R", "draw <- function(shade) print( sh§ade ) # shade\n", "( shade )", "(shade)"},
		{"Ink.swift", "func draw(_ shade: Int) -> Int { sh§ade+1 } // shade\n", "shade+1", "shade + 1"},
		{"ink.sql", "CREATE TABLE paint (shade INT);\nSELECT sh§ade+1 FROM paint; -- shade\n", "shade+1", "shade + 1"},
		{"ink.ps1", "function Invoke-Ink($shade) { Write-Output ${sh§ade} } # shade\n", "", ""},
		{"ink.pl", "sub draw { my $shade=1; return $sh§ade; } # shade\n", "$shade=1", "$shade = 1"},
		{"ink.ex", "defmodule Ink do\n  def draw(shade), do: sh§ade+1 # shade\nend\n", "shade+1", "shade + 1"},
		{"Ink.hs", "draw shade = sh§ade + 1 -- shade\n", "", ""},
		{"ink.jl", "draw( shade ) = sh§ade + 1 # shade\n", "( shade )", "(shade)"},
		{"ink.clj", "(defn draw [shade] (+ sh§ade 1)) ; shade\n", "", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, false)
			s.ctx = t.Context()
			head, tail, _ := strings.Cut(tc.marked, "§")
			text := head + tail
			p := params{Document: document{URI: uri}}
			query := func(method string) any {
				t.Helper()
				result, err := s.query(request{Method: "textDocument/" + method}, p)
				if err != nil {
					t.Fatalf("%s: %v", method, err)
				}
				return result
			}
			change := func(version int, src string) {
				edit := params{Document: document{URI: uri, Version: version}}
				edit.Changes = []struct {
					Text string `json:"text"`
				}{{Text: src}}
				s.changeDocument("textDocument/didChange", edit)
			}

			broken := text + ")"
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: broken, Version: 1}})
			report := query("diagnostic").(obj)
			items := report["items"].([]protocol.Diagnostic)
			if report["kind"] != "full" || report["oneLsp"].(protocol.Check).State != "syntaxOnly" ||
				len(items) != 1 || items[0].Severity != 2 || items[0].Code != "syntax" ||
				!strings.HasSuffix(outlineText(t, broken, items[0].Range), ")") {
				t.Fatalf("expected a syntax warning at the stray parenthesis: %+v", report)
			}
			p.PreviousResultID = report["resultId"].(string)
			if same := query("diagnostic").(obj); same["kind"] != "unchanged" || same["items"] != nil {
				t.Errorf("unchanged version returned %+v", same)
			}
			if edits := query("formatting").([]protocol.TextEdit); len(edits) != 0 {
				t.Errorf("formatted a broken buffer: %+v", edits)
			}
			change(2, text)
			fixed := query("diagnostic").(obj)
			if fixed["kind"] != "full" || fixed["resultId"] == p.PreviousResultID || *fixed["version"].(*int) != 2 ||
				fixed["oneLsp"].(protocol.Check).State != "syntaxOnly" || len(fixed["items"].([]protocol.Diagnostic)) != 0 {
				t.Fatalf("stale diagnostics after repair: %+v", fixed)
			}

			pos := syntax.Positions([]byte(text))
			p.Position = pos(len(head))
			// A real binding can be highlighted without being safe to rename.
			raw, err := json.Marshal(query("documentHighlight"))
			var hits []protocol.Location
			if err != nil || json.Unmarshal(raw, &hits) != nil || len(hits) != 2 ||
				!hits[0].Range.Contains(pos(strings.Index(text, "shade"))) || !hits[1].Range.Contains(p.Position) {
				t.Errorf("want just the declaration and use, got %s", raw)
			}
			if got := query("prepareRename"); got != nil {
				t.Errorf("prepared unsupported rename: %+v", got)
			}
			p.NewName = "hue"
			if got, failure := s.query(request{Method: "textDocument/rename"}, p); got != nil || failure == nil || failure.Code != -32803 {
				t.Errorf("unsupported rename returned %+v, error %+v", got, failure)
			}

			edits := query("formatting").([]protocol.TextEdit)
			formatted := text
			limit := len(text)
			for i := len(edits) - 1; i >= 0; i-- {
				e := edits[i]
				start, ok := protocol.Offset(text, e.Range.Start)
				end, valid := protocol.Offset(text, e.Range.End)
				if !ok || !valid || start > end || end > limit || strings.Trim(text[start:end]+e.NewText, " \t") != "" {
					t.Fatalf("invalid whitespace edit: %+v", e)
				}
				formatted = formatted[:start] + e.NewText + formatted[end:]
				limit = start
			}
			if want := strings.Replace(text, tc.before, tc.after, 1); formatted != want {
				t.Errorf("formatted %q, want %q", formatted, want)
			}
			change(3, formatted)
			if edits := query("formatting").([]protocol.TextEdit); len(edits) != 0 {
				t.Errorf("unstable second pass: %+v", edits)
			}

			// Complete a partial token, without the old suffix in the index.
			partial := head + strings.TrimPrefix(tail, "ade")
			change(4, partial)
			completions := query("completion").([]protocol.Completion)
			if len(completions) != 1 || completions[0].Label != "shade" {
				t.Errorf("local completion returned %+v", completions)
			} else if tc.path == "ink.ps1" {
				e := completions[0].TextEdit
				if e == nil || e.NewText != "shade" || outlineText(t, partial, e.Range) != "sh" {
					t.Errorf("completion must preserve the PowerShell sigil and braces: %+v", e)
				}
			}
			p.Position = syntax.Positions([]byte(partial))(strings.LastIndex(partial, "shade") + len("sh"))
			if got := query("completion").([]protocol.Completion); len(got) != 0 {
				t.Errorf("comment completion returned %+v", got)
			}
		})
	}
}
