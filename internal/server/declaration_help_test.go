package server

import (
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func declarationHelpAt(t *testing.T, s *session, uri, src, token string) (*syntax.Signature, int) {
	t.Helper()
	i := strings.LastIndex(src, token)
	if i < 0 {
		t.Fatalf("missing cursor %q", token)
	}
	p := params{Document: document{URI: uri}, Position: syntax.Positions([]byte(src))(i)}
	got, failure := s.query(request{Method: "textDocument/signatureHelp"}, p)
	if failure != nil {
		t.Fatal(failure)
	}
	if got == nil {
		return nil, -1
	}
	reply, _ := got.(map[string]any)
	sigs, _ := reply["signatures"].([]*syntax.Signature)
	active, ok := reply["activeParameter"].(int)
	if len(sigs) != 1 || !ok || reply["activeSignature"] != 0 {
		t.Fatalf("unexpected signature help %+v", got)
	}
	return sigs[0], active
}

func TestSourceDeclarationHelp(t *testing.T) {
	for _, tc := range []struct {
		path, decl, call, header, first, second string
	}{
		{"units.rb", "def scale(a, b)\n a + b\nend", "scale(inner(1, 2), 79)", "def scale(a, b)", "a", "b"},
		{"units.R", "scale <- function(a, b) a + b", "print(\"📏\", scale(inner(1, 2), 79))", "scale <- function(a, b)", "a", "b"},
		{"units.swift", "func scale(_ a: Int, _ b: Int) -> Int { a + b }", "let value = scale(inner(1, 2), 79)", "func scale(_ a: Int, _ b: Int) -> Int", "_ a: Int", "_ b: Int"},
		{"units.ex", "defmodule Units do\n  def scale(a, b), do: a + b\nend", "Units.scale(inner(1, 2), 79)", "def scale(a, b)", "a", "b"},
		{"units.jl", "scale(a, b) = a + b", "scale(inner(1, 2), 79)", "scale(a, b)", "a", "b"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, false)
			s.ctx = t.Context()
			text := tc.decl + "\n" + tc.call + "\n"
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: text, Version: 1}})
			for active, token := range []string{"inner", "79"} {
				sig, got := declarationHelpAt(t, s, uri, text, token)
				if sig == nil || got != active || sig.Label != tc.header || len(sig.Parameters) != 2 ||
					sig.Parameters[0].Label != tc.first || sig.Parameters[1].Label != tc.second {
					t.Fatalf("at %q got %+v parameter %d, want %q parameter %d", token, sig, got, tc.header, active)
				}
			}
			if sig, _ := declarationHelpAt(t, s, uri, text, "\n"); sig != nil {
				t.Fatalf("outside call got %+v", sig)
			}
		})
	}
}

func TestSourceDeclarationHelpDeclines(t *testing.T) {
	for _, tc := range []struct{ path, src string }{
		{"units.rb", "def scale(a, b)\n a + b\nend\nscale(*xs, 79)\n"},
		{"units.rb", "def scale(a)\n a\nend\nscale(1, 79)\n"},
		{"units.R", "scale <- function(a, b) a+b\nscale(b=1, a=79)\n"},
		{"units.R", "scale <- function(a, b) a+b\n1 |> scale(79)\n"},
		{"units.R", "scale <- function(a, ...) a\nscale(1, 79)\n"},
		{"units.R", "scale <- function(a) a\n# scale(79)\n"},
		{"units.swift", "func scale(_ n: Int, plus b: Int) -> Int { n + b }\nlet x = scale(1, plus: 79)\n"},
		{"units.ex", "defmodule Units do\n  def scale(a, b), do: a + b\nend\n1 |> Units.scale(79)\n"},
		{"units.ex", "defmodule Units do\n  def scale(0), do: 0\n  def scale(n), do: n * 2\nend\nUnits.scale(79)\n"},
		{"units.jl", "scale(a, b) = a + b\nscale(xs..., 79)\n"},
		{"units.jl", "scale(a, b) = a + b\nscale(1; b=79)\n"},
		{"units.jl", "scale(a=79) = a + 1\n"},
		{"units.pl", "use v5.36; sub scale ($a) { $a }\nscale(79);\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, false)
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: tc.src, Version: 1}})
			if sig, _ := declarationHelpAt(t, s, uri, tc.src, "79"); sig != nil {
				t.Fatalf("unexpected signature %+v", sig)
			}
		})
	}
}
