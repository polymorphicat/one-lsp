package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestIndexedDocumentSymbols(t *testing.T) {
	for _, tc := range []struct {
		path, source, target, container string
		kind                            int
		body                            string // Empty when the complete flat response is expected.
	}{
		{"pen.rb", "module Ink\n  class Pen\n    def self.draw(x)\n      x\n    end\n  end\nend\n",
			"Ink/Pen/draw", "Ink::Pen", 6, "def self.draw(x)\n      x\n    end"},
		{"scale.R", "offset <- 1\nadjust <- function(x) x + offset\n",
			"adjust", "", 12, "adjust <- function(x) x + offset"},
		{"Pen.swift", "public struct Pen {\n    /* 🎨 */ public let hue: Int\n    public func draw() -> Int { hue }\n}\n",
			"Pen/hue", "Pen", 7, "public let hue: Int"},
		{"ink.ps1", "function Format-Ink {\n  function Set-Pen { \"x\" }\n  Set-Pen\n}\n",
			"Format-Ink/Set-Pen", "Format-Ink", 12, "function Set-Pen { \"x\" }"},
		{"catalog.sql", "CREATE TABLE shop.products (id INTEGER, title TEXT);\n",
			"shop.products/title", "shop.products", 8, "title TEXT"},
		// The indexed selection excludes the quotes of a SQL literal.
		{"quoted.sql", "CREATE TABLE items (id INTEGER, \"Product Name\" TEXT);\n",
			"Product Name", "items", 8, ""},
		{"pen.ex", "defmodule Palette.Pen do\n  def draw(x), do: x\n  def draw(x, y), do: x + y\n  defp adjust(level), do: level * 2\nend\n",
			"Palette.Pen/adjust", "Palette.Pen", 12, "defp adjust(level), do: level * 2"},
		{"Ink.hs", "module Palette.Ink where\ndraw :: Int -> Int\ndraw 0 = 1\ndraw n = n\n",
			"draw", "", 12, ""},
		{"Pen.pm", "package Ink::Pen;\nsub draw { return 1; }\n1;\n",
			"draw", "Ink::Pen", 12, ""},
		{"ink.clj", "(ns paint.ink)\n(defn- wipe [brush] brush)\n",
			"wipe", "", 12, "(defn- wipe [brush] brush)"},
		{"ink.jl", "module Ink\nstruct Pen\n    hue::Int\nend\ndraw(p::Pen) = p.hue\nend\n",
			"Ink/Pen/hue", "Pen", 8, "hue::Int"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, uri := outlineSession(t, tc.path, false)
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: uri, Text: tc.source, Version: 1}})
			value := outlineQuery(t, s, uri)
			flat, ok := value.([]protocol.SymbolInfo)
			if !ok {
				t.Fatalf("expected flat symbols, got %T", value)
			}
			name := tc.target[strings.LastIndex(tc.target, "/")+1:]
			i := slices.IndexFunc(flat, func(sym protocol.SymbolInfo) bool {
				return sym.Name == name && sym.Kind == tc.kind && sym.Container == tc.container
			})
			if i < 0 || flat[i].Location.URI != uri || outlineText(t, tc.source, flat[i].Location.Range) != name {
				t.Fatalf("missing or misplaced %q in %+v", name, flat)
			}
			s.hierarchicalSymbols = true
			value = outlineQuery(t, s, uri)
			if tc.body == "" {
				if got, ok := value.([]protocol.SymbolInfo); !ok || !slices.Equal(got, flat) {
					t.Fatalf("lost flat symbols: %+v", value)
				}
				return
			}
			nodes, ok := value.([]*protocol.DocumentSymbol)
			if !ok {
				t.Fatalf("expected nested symbols, got %T", value)
			}
			var walk func(string, []*protocol.DocumentSymbol)
			seen := make(map[protocol.Range]bool)
			walk = func(prefix string, nodes []*protocol.DocumentSymbol) {
				for _, node := range nodes {
					if seen[node.Selection] {
						t.Fatalf("duplicate symbol %+v", node)
					}
					seen[node.Selection] = true
					if node.Selection == flat[i].Location.Range {
						if prefix+node.Name != tc.target || node.Kind != tc.kind ||
							outlineText(t, tc.source, node.Range) != tc.body {
							t.Fatalf("incorrect %q under %q: %+v", name, prefix, node)
						}
					}
					walk(prefix+node.Name+"/", node.Children)
				}
			}
			walk("", nodes)
			for _, sym := range flat {
				if !seen[sym.Location.Range] {
					t.Errorf("lost symbol %+v", sym)
				}
			}
		})
	}
}
