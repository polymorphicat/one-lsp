package lexical

import (
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestRubyLexicalScopes(t *testing.T) {
	const uri = "file:///src/app.rb"
	clean := strings.NewReplacer("§", "", "¤", "")
	for _, tc := range []struct{ name, text string }{
		{"parameter", `x = 2; def sum(¤x); §x + 1; end`},
		{"default argument", `def size(¤width, height = §width); height; end`},
		{"keyword argument", `def size(¤width: 2); §width; end`},
		{"rest argument", `def first(*¤values); §values.first; end`},
		{"method cannot capture", `secret = 2; def read; §secret; end`},
		{"class cannot capture", `secret = 2; class Reader; §secret; end`},
		{"class body cannot become a method local", `class Reader; secret = 1; def read; §secret; end; end`},
		{"block parameter", `item = 1; [2].map { |¤item| §item }`},
		{"block local", `item = 1; [2].each { |n; ¤item| item = n; §item }`},
		{"block capture", `¤total = 0; [2].each do |n| §total += n; end`},
		{"capture after shadow", `¤item = 1; [2].map { |item| item }; §item`},
		{"no block escape", `[2].map { |item| item }; §item`},
		{"lambda", `item = 2; fn = ->(¤item) { §item }`},
		{"multiple assignment", `head, *¤rest = [1, 2, 3]; §rest`},
		{"read before assignment", `§item; item = 1`},
		{"same local across writes", `¤item = 1; item += 2; §item`},
		{"UTF-16 interpolation", `¤item = 1; "🌿 #{§item}"`},
		{"plain string", `item = 1; '§item'`},
		{"symbol", `item = 1; :§item`},
		{"bare method", `def ¤size; 2; end; §size`},
		{"parentheses bypass local", `def ¤size; 2; end; size = 1; §size()`},
		{"bare variable", `def size; 2; end; ¤size = 1; §size`},
		{"forward method", `def render; §escape("x"); end; def ¤escape(x); x; end`},
		{"instance self", `class A; def ¤paint; 1; end; def draw; self.§paint; end; end`},
		{"singleton self", `class A; def self.¤paint; 1; end; def self.draw; §paint; end; end`},
		{"singleton class", `class A; class << self; def ¤paint; 1; end; end; end; A.§paint`},
		{"private helper", `class A; private def ¤paint; 1; end; def draw; §paint; end; end`},
		{"dynamic owner", `Class.new do; def draw; 1; end; end; §draw`},
		{"conditional method", `if enabled; def draw; 1; end; end; §draw`},
		{"class method", `class A; def draw; end; def self.¤draw; end; end; A.§draw`},
		{"instance method", `class A; def ¤draw; end; def self.draw; end; end; A.new.§draw`},
		{"constructed local", `class A; def ¤draw; end; end; pen = A.new; pen.§draw`},
		{"lost receiver", `class A; def draw; end; end; pen = A.new; pen = factory(); pen.§draw`},
		{"conditional write", `class A; def draw; end; end; pen = A.new; pen = other if test; pen.§draw`},
		{"dynamic receiver", `class A; def draw; end; end; def show(pen); pen.§draw; end`},
		{"setter is not a getter", `class A; def draw; end; def test; self.§draw = 3; end; end`},
		{"no guessed singleton", `class A; def draw; end; end; A.§draw`},
		{"no guessed instance", `class A; def self.draw; end; end; A.new.§draw`},
		{"instance field", `class A; def initialize(x); ¤@x = x; end; def read; §@x; end; end`},
		{"field ownership", `class A; def initialize; @x = 1; end; def self.read; §@x; end; end`},
		{"nested constant", `VALUE = 0; module A; ¤VALUE = 1; class B; def read; §VALUE; end; end; end`},
		{"later nested constant", `VALUE = 0; module A; def self.read; §VALUE; end; ¤VALUE = 1; end`},
		{"root constant", `¤VALUE = 0; module A; VALUE = 1; def self.read; ::§VALUE; end; end`},
		{"qualified class", `module Ink; end; class Ink::¤Pen; end; Ink::§Pen`},
		{"unrelated qualifier", `module Ink; class Pen; end; end; Other::§Pen`},
		{"conflicting declarations", `def draw; 1; end; def draw; 2; end; §draw`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := namespaceProject(t, map[string]string{uri: clean.Replace(tc.text)}, false)
			position := func(marker string) protocol.Position {
				first, _, _ := strings.Cut(tc.text, marker)
				return renamePosition(clean.Replace(first))
			}
			at := position("§")
			got := idx.Definition(uri, at)
			if !strings.Contains(tc.text, "¤") {
				if len(got) != 0 {
					t.Fatalf("unexpected target %+v", got)
				}
				return
			}
			want := position("¤")
			if len(got) != 1 || got[0].URI != uri || got[0].Range.Start != want {
				t.Fatalf("want %+v, got %+v", want, got)
			}
			refs := idx.References(t.Context(), uri, want, false)
			if !slices.ContainsFunc(refs, func(r protocol.Location) bool { return r.Range.Start == at }) {
				t.Fatalf("missing reverse reference at %+v in %+v", at, refs)
			}
		})
	}
}

func TestRubyRequireRelative(t *testing.T) {
	const caller = "file:///src/bin/run.rb"
	const lib = "file:///src/lib/ink.rb"
	const source = `module Ink
  class Pen
    def self.draw(value)
      value
    end
    def draw(value)
      value.upcase
    end
  end
end
`
	const code = `require_relative "../lib/index"
Ink::Pen.draw("red")
Ink::Pen.new.draw("blue")
Ink::Pen.draw("green")
`
	const index = "file:///src/lib/index.rb"
	files := map[string]string{
		caller: code, index: "require_relative('ink.rb')", lib: "require_relative 'index'\n" + source,
		"file:///src/ignored.rb":   source,
		"file:///other/lib/ink.rb": source,
	}
	for _, cached := range []bool{false, true} {
		idx := namespaceProject(t, files, cached)
		path := protocol.FilePath(caller)
		if deps := idx.Dependencies(path, idx.knownModule); !slices.Equal(deps, []string{protocol.FilePath(index)}) {
			t.Fatalf("dependencies %v", deps)
		}
		for _, pos := range []struct {
			line, column             uint32
			uri                      string
			targetLine, targetColumn uint32
		}{
			{0, 20, index, 0, 0}, {1, 0, lib, 1, 7}, {1, 5, lib, 2, 8},
			{1, 9, lib, 3, 13}, {2, 13, lib, 6, 8}, {3, 9, lib, 3, 13},
		} {
			at := protocol.Position{Line: pos.line, Character: pos.column}
			want := protocol.Position{Line: pos.targetLine, Character: pos.targetColumn}
			got := idx.Definition(caller, at)
			if len(got) != 1 || got[0].URI != pos.uri || got[0].Range.Start != want {
				t.Fatalf("cached=%t at %+v want %s %+v, got %+v", cached, at, pos.uri, want, got)
			}
			if (len(idx.RubyImplementation(caller, at)) == 1) != (pos.column == 9 || pos.column == 13) {
				t.Fatalf("unexpected implementation at %+v", at)
			}
		}
		at := protocol.Position{Line: 1, Character: 9}
		if idx.ScopeAt(path, at) != Imports || idx.LookupName(path, at) != "draw" || !idx.UsesInclude(path, "draw") {
			t.Fatal("qualified spelling did not reach the import search")
		}
		refs := idx.References(t.Context(), caller, at, false)
		if len(refs) != 2 || refs[0].URI != caller || refs[0].Range.Start != at || refs[1].Range.Start.Line != 3 {
			t.Fatalf("class and instance references were mixed %+v", refs)
		}
		if members := idx.Symbols(lib, "draw"); len(members) != 2 || members[0].Container != "Ink::Pen" || members[0].Kind != 6 {
			t.Fatalf("missing nested symbols %+v", members)
		}
		before := idx.DiskFile(caller)
		idx.Remove(lib)
		if len(idx.Definition(caller, at)) != 0 {
			t.Fatal("deleted module still supplied a definition")
		}
		if err := idx.Update(lib, []byte(source)); err != nil {
			t.Fatal(err)
		}
		if defs := idx.Definition(caller, at); len(defs) != 1 || defs[0].Range.Start.Line != 2 || idx.DiskFile(caller) != before {
			t.Fatalf("stale imported location %+v", defs)
		}
	}
}

func TestRubyRejectUnprovenImports(t *testing.T) {
	const uri = "file:///src/run.rb"
	const lib = "file:///src/ink.rb"
	const body = "def shade; 'red'; end"
	idx := namespaceProject(t, map[string]string{
		lib:                        body,
		"file:///src/other.rb":     body,
		"file:///other/ink.rb":     body,
		"file:///src/unrelated.rb": body,
	}, false)
	for _, code := range []string{
		`§shade`,
		`§shade; require_relative 'ink'`,
		`require 'ink'; §shade`,
		`require_relative name; §shade`,
		`require_relative "#{name}"; §shade`,
		`require_relative 'ink' if loaded; §shade`,
		`def setup; require_relative 'ink'; end; §shade`,
		`loader.require_relative('ink'); §shade`,
		`require_relative '../other/ink'; §shade`,
		`require_relative '/src/ink'; §shade`,
		`require_relative 'missing'; §shade`,
		`require_relative 'ink'; require_relative 'other'; §shade`,
		`require_relative 'ink'; def shade; 'blue'; end; §shade`,
		`require_relative 'ink'; unknown.§shade`,
	} {
		before, after, _ := strings.Cut(code, "§")
		if err := idx.Update(uri, []byte(before+after)); err != nil || idx.Partial(uri) {
			t.Fatalf("parse %q: %v %v", code, err, idx.Problems(uri))
		}
		if got := idx.Definition(uri, renamePosition(before)); len(got) != 0 {
			t.Errorf("%q: unexpected target %+v", code, got)
		}
	}
	const stages = "require_relative 'ink'\nshade\nrequire_relative 'other'\nshade"
	if err := idx.Update(uri, []byte(stages)); err != nil {
		t.Fatal(err)
	}
	if refs := idx.References(t.Context(), lib, protocol.Position{Character: 4}, false); len(refs) != 1 || refs[0].URI != uri || refs[0].Range.Start.Line != 1 {
		t.Fatalf("later requires changed the earlier binding %+v", refs)
	}
}

func TestRubyCompletionAndRecovery(t *testing.T) {
	const uri = "file:///src/run.rb"
	const lib = "file:///src/ink.rb"
	idx := namespaceProject(t, map[string]string{
		uri: "require_relative 'missing'",
		lib: "class Pen; def self.draw; end; def drip; end; end",
	}, false)
	before := idx.DiskFile(uri)
	for _, item := range []struct{ code, want string }{
		{"require_relative 'ink'\nPen.dr§", "draw"},
		{"require_relative 'ink'\nPen.new.dr§", "drip"},
		{"require_relative 'ink'\nx = Pen.new\nx.dr§", "drip"},
		{"require_relative 'ink'\ndef run(x); x.dr§; end", ""},
		{"def run(value); va§; end", "value"},
		{"require_relative 'ink'\n# Pen.dr§", ""},
	} {
		prefix, suffix, _ := strings.Cut(item.code, "§")
		var labels []string
		for _, completion := range idx.Complete(uri, prefix+suffix, renamePosition(prefix)) {
			labels = append(labels, completion.Label)
		}
		if !slices.Equal(labels, strings.Fields(item.want)) || before != idx.DiskFile(uri) {
			t.Errorf("%s: got %v, want %q, without changing the live file", item.code, labels, item.want)
		}
	}
	if err := idx.Update(uri, []byte("def broken(value)\n")); err != nil || !idx.Partial(uri) || len(idx.Problems(uri)) == 0 {
		t.Fatalf("expected syntax recovery, got %v %v", err, idx.Problems(uri))
	}
	idx.Remove(lib)
	idx.Remove(uri)
	if usage := idx.Usage("ruby"); usage.Files != 0 || usage.Bytes != 0 {
		t.Fatalf("unreleased scans %+v", usage)
	}
}
