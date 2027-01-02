package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func declarationHoverAt(t *testing.T, s *session, uri, src, token string) string {
	t.Helper()
	i := strings.LastIndex(src, token)
	if i < 0 {
		t.Fatalf("missing cursor %q", token)
	}
	p := params{Document: document{URI: uri}, Position: syntax.Positions([]byte(src))(i)}
	got, failure := s.query(request{Method: "textDocument/hover"}, p)
	if failure != nil {
		t.Fatal(failure)
	}
	if got == nil {
		return ""
	}
	reply, _ := got.(map[string]any)
	contents, _ := reply["contents"].(map[string]string)
	if contents["kind"] != "plaintext" || contents["value"] == "" {
		t.Fatalf("unexpected hover %+v", got)
	}
	return contents["value"]
}

func TestSourceDeclarationHover(t *testing.T) {
	for _, tc := range []struct {
		target, source, caller, use, token, header, comment string
	}{
		{"lib/units.rb", "module Units\n  def self.scale(n)\n    n * 2\n  end\nend\n",
			"caller.rb", "require_relative \"lib/units\"\nputs Units.scale(7)", "scale", "def self.scale(n)", "#"},
		{"R/units.R", "scale.value <- function(n) n * 2\n",
			"caller.R", "source(\"R/units.R\")\nreading <- scale.value(7)", "scale.value", "scale.value <- function(n)", "#"},
		{"Sources/Units/Units.swift", "public func scale(_ n: Int) -> Int { n * 2 }\n",
			"Sources/App/Caller.swift", "import Units\nfunc result() -> Int { Units.scale(7) }", "scale", "public func scale(_ n: Int) -> Int", "//"},
		{"catalog.sql", "CREATE TABLE shop.products (price INTEGER);\n",
			"query.sql", "SELECT p.price FROM shop.products AS p;", "products", "CREATE TABLE shop.products", "--"},
		{"lib/units.ps1", "function Convert-Reading($n) { $n * 2 }\n",
			"caller.ps1", ". \"$PSScriptRoot/lib/units.ps1\"\nConvert-Reading 7", "Convert-Reading", "function Convert-Reading($n)", "#"},
		{"lib/Meter/Units.pm", "package Meter::Units;\nuse v5.36;\nsub scale ($n) { $n * 2 }\n1;\n",
			"caller.pl", "use v5.36;\nuse lib 'lib';\nuse Meter::Units;\nmy $reading = Meter::Units::scale(7);", "scale", "sub scale ($n)", "#"},
		{"lib/units.ex", "defmodule Units do\n  def scale(n), do: n * 2\nend\n",
			"caller.exs", "Code.require_file(\"lib/units.ex\", __DIR__)\nreading = Units.scale(7)", "scale", "def scale(n)", "#"},
		{"Units.hs", "module Units where\n\nscale n = n * 2\n",
			"Main.hs", "module Main where\nimport Units (scale)\nmain = print (scale 7)", "scale", "scale n", "--"},
		{"lib/units.jl", "module Units\nfunction scale(n)\n    n * 2\nend\nend\n",
			"caller.jl", "include(\"lib/units.jl\")\nreading = Units.scale(7)", "scale", "function scale(n)", "#"},
		{"src/meter/units.clj", "(ns meter.units)\n(defn scale [n] (* n 2))\n",
			"src/meter/caller.clj", "(ns meter.caller (:require [meter.units :refer [scale]]))\n(def reading (scale 7))", "scale", "(defn scale [n]", ";"},
	} {
		t.Run(sourceLanguage(tc.caller), func(t *testing.T) {
			root := t.TempDir()
			for _, path := range []string{tc.target, tc.caller} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := tsGraphWriter(t, root)
			if sourceLanguage(tc.caller) == "swift" {
				write("Package.swift", "// swift-tools-version: 5.9\nimport PackageDescription\nlet package = Package(name: \"Meter\", targets: [.target(name: \"Units\"), .target(name: \"App\", dependencies: [\"Units\"])])\n")
			}
			write(tc.target, tc.source)
			uri := write(tc.caller, tc.use)
			s := tsSession(t, root, sourceLanguage(tc.caller))
			s.ctx = t.Context()
			text := tc.use + "\n" + tc.comment + " " + tc.token + "\n"
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: text, Version: 1}})
			if got := declarationHoverAt(t, s, uri, tc.use, tc.token); got != tc.header {
				t.Errorf("hover %q, want %q", got, tc.header)
			}
			switch sourceLanguage(tc.caller) {
			case "ruby", "r", "swift", "elixir", "julia":
				sig, active := declarationHelpAt(t, s, uri, tc.use, "7")
				if sig == nil || sig.Label != tc.header || active != 0 || len(sig.Parameters) != 1 {
					t.Errorf("cross-file signature %+v parameter %d, want %q", sig, active, tc.header)
				}
			}
			if got := declarationHoverAt(t, s, uri, text, tc.token); got != "" {
				t.Errorf("comment produced %q", got)
			}
		})
	}
}

func TestSourceDeclarationHoverVersions(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write := tsGraphWriter(t, root)
	const decl = "scale <- function(n) n * 2\n"
	const call = "source(\"lib/units.R\")\nprint(\"📏\", scale(7))\n"
	target := write("lib/units.R", decl)
	uri := write("caller.R", call)
	s := tsSession(t, root, "r")
	s.ctx = t.Context()
	check := func(want string) {
		t.Helper()
		if got := declarationHoverAt(t, s, uri, call, "scale"); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		sig, _ := declarationHelpAt(t, s, uri, call, "7")
		if (sig == nil) != (want == "") || sig != nil && sig.Label != want {
			t.Fatalf("got signature %+v, want %q", sig, want)
		}
	}
	check("scale <- function(n)")
	// Neither the index's original header nor a same-size replacement on
	// disk is authorized until a new version reaches the session.
	write("lib/units.R", "scale <- function(x) x * 2\n")
	check("")
	overlay := "scale <- function(amount) amount * 3\n"
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: target, Text: overlay, Version: 1}})
	check("scale <- function(amount)")
	if got := declarationHoverAt(t, s, target, overlay, "amount"); got != "" {
		t.Fatalf("parameter inherited enclosing hover %q", got)
	}
	// The most specific workspace root must agree at both endpoints.
	s.roots = append(s.roots, filepath.Join(root, "lib"))
	check("")
	s.roots = s.roots[:len(s.roots)-1]
	write("caller.R", strings.Replace(call, "scale", "other", 1))
	check("")
}

func TestSourceDeclarationHoverBounds(t *testing.T) {
	for _, tc := range []struct{ path, src, token, want string }{
		{"units.hs", "module Units where\nscale :: Int -> Int\nscale n = n * 2\nmain = print (scale 7)\n", "scale", "scale :: Int -> Int"},
		{"units.jl", "scale(x) = x * 2\nprintln(scale(5))\n", "scale", "scale(x)"},
		{"units.R", "scale <- function(" + strings.Repeat(" ", 4096) + "n) n * 2\nscale(7)\n", "scale", ""},
		{"units.R", "scale <- function(n) n * 2\nvalue <- scale(7)\nprint(value)\n", "value", ""},
		{"units.rb", "def scale(n)\n n\nend\ndef scale(n)\n n*2\nend\nscale(7)\n", "scale", ""},
		{"units.ex", "defmodule Units do\n  def scale n, do: n * 2\nend\nUnits.scale(7)\n", "scale", ""},
		{"units.sql", "CREATE TABLE a.tbl (n INT);\nSELECT n FROM other.tbl;\n", "tbl", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, false)
			s.ctx = t.Context()
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: tc.src, Version: 1}})
			if got := declarationHoverAt(t, s, uri, tc.src, tc.token); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
