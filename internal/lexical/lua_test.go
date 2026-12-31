package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func luaAt(t *testing.T, text, pattern string) protocol.Position {
	t.Helper()
	before, after, ok := strings.Cut(pattern, "|")
	start := strings.Index(text, before+after)
	if !ok || start < 0 {
		t.Fatalf("missing pattern %q in %q", pattern, text)
	}
	return renamePosition(text[:start+len(before)])
}

func TestLuaStaticModulesAndScopes(t *testing.T) {
	const (
		lib    = "file:///src/pkg/lib/init.lua"
		caller = "file:///src/run.lua"
		source = `local M={}
local function secret() end
function M.scale(n, factor) return n*factor end
function M:apply(n) return self.scale(n, 2) end
return M`
		use = `local api = require "pkg.lib"
local saved = api
local function run(api) return api.scale(9) end
local mark = "🎈"; local scaled = saved.scale(2, 4)
do local api = api; api:apply(7) end
return api["scale"](scaled)`
	)
	idx := New("/src", "/other")
	for uri, text := range map[string]string{lib: source, caller: use,
		"file:///other/pkg/lib.lua": "return {scale = 3}",
		"file:///src/another.lua":   "local M={} function M.scale() end return M"} {
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	want := luaAt(t, source, "function M.|scale")
	for _, tc := range []struct {
		query, uri string
		decl       protocol.Position
	}{
		{"|pkg.lib", lib, protocol.Position{}},
		{"saved.|scale", lib, want},
		{"[\"|scale\"]", lib, want},
		{"api:|apply", lib, luaAt(t, source, "function M:|apply")},
		{"local api = |api;", caller, luaAt(t, use, "local |api = require")},
		{"return |api.scale", caller, luaAt(t, use, "run(|api)")},
	} {
		got := idx.Definition(caller, luaAt(t, use, tc.query))
		if len(got) != 1 || got[0].URI != tc.uri || got[0].Range.Start != tc.decl {
			t.Errorf("%q: %v", tc.query, got)
		}
	}
	if defs := idx.Definition(caller, luaAt(t, use, "return api.|scale")); len(defs) != 0 {
		t.Errorf("shadowed parameter leaked: %v", defs)
	}
	refs := idx.References(context.Background(), lib, want, true)
	if len(refs) != 4 {
		t.Errorf("scale sites = %v", refs)
	}
	read := func(uri string) (string, error) {
		if uri == lib {
			return source, nil
		}
		return use, nil
	}
	_, _, edits, err := idx.RenameSites(context.Background(), caller, luaAt(t, use, "saved.|scale"), "multiply", read)
	if err != nil || !slices.Equal(edits, refs) {
		t.Errorf("rename: %v %v", edits, err)
	}
	if _, _, _, err := idx.RenameSites(context.Background(), lib, want, "apply", read); err == nil {
		t.Error("rename introduces duplicate member")
	}
}

func TestLuaModulePatterns(t *testing.T) {
	const caller = "file:///src/app/run.lua"
	const lib = "file:///src/lib.lua"
	cases := []struct{ title, source, expr, target string }{
		{"literal table", "return {scale=function(x) return x*2 end}", `require("../lib").scale(1)`, "{|scale"},
		{"static dotted alias", "local f = {}; f.scale=print; return f", `local x = require "lib"; return x.scale`, "f.|scale"},
		{"nested field", "return {a={scale=1}}", `local x = require('lib'); return x.a.scale`, "{|scale"},
		{"factory", "local function new() local X={} function X:scale() end return X end return {new=new}", `local x = require('lib').new(); return x:scale()`, "X:|scale"},
		{"metatable", "local X={}; X.__index=X; function X.new() return setmetatable({},X) end function X:scale() end return X", `local Y=require('lib'); local y=Y.new();return y:scale()`, "X:|scale"},
		{"returned function", "return function() return {scale=1} end", `local f = require('lib'); return f().scale`, "{|scale"},
		{"documented namespace", "-- @function service.gauge.scale\nlocal function scale(x) return x end", `local g=service.gauge;return g.scale(1)`, "function |scale"},
		{"shadowed require", "return {scale=42}", `local function require(x) end local x=require('lib'); return x.scale`, ""},
		{"dynamic require", "return {scale=1}", `local mod = "lib"; return require(mod).scale`, ""},
		{"sibling root", "return {scale=1}", `return require('../../external/lib').scale`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			idx := New("/src", "/external")
			for uri, text := range map[string]string{caller: tc.expr, lib: tc.source, "file:///external/lib.lua": tc.source} {
				if err := idx.Update(uri, []byte(text)); err != nil {
					t.Fatal(err)
				}
				if idx.Partial(uri) {
					t.Fatalf("unexpected recovery %q: %v", text, idx.Problems(uri))
				}
			}
			defs := idx.Definition(caller, luaAt(t, tc.expr, "|scale"))
			if tc.target == "" {
				if len(defs) != 0 {
					t.Errorf("unexpected match: %v", defs)
				}
			} else if len(defs) != 1 || defs[0].URI != lib || defs[0].Range.Start != luaAt(t, tc.source, tc.target) {
				t.Errorf("got %v", defs)
			}
		})
	}
}

func TestLuaCompletionAndUpdates(t *testing.T) {
	const uri = "file:///src/demo.lua"
	const dep = "file:///src/pkg.lua"
	idx := New("/src")
	if err := idx.Update(dep, []byte("local M={} local secret=1 function M:show() end function M:sleep() end return M")); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]string{
		"return obj.":                       "show sleep",
		"obj:s":                             "show sleep",
		"obj:sh":                            "show",
		"local obj={shut=3}; return obj.sh": "shut",
		"local share=3; return sh":          "share",
		"local shower=3; do local shelf=4 end return sh": "shower",
		"local show=7; -- sh":                            "",
		"local show=7; return 'sh":                       "",
	} {
		text := "local obj=require('pkg')\n" + code
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
		before := idx.DiskFile(uri)
		var labels []string
		for _, item := range idx.Complete(uri, text, renamePosition(text)) {
			labels = append(labels, item.Label)
		}
		if strings.Join(labels, " ") != want || before != idx.DiskFile(uri) {
			t.Errorf("%s: got %q want %q", code, labels, want)
		}
	}
}

func TestLuaStaticDiagnostics(t *testing.T) {
	const uri = "file:///src/test.lua"
	idx := New("/src")
	for _, tc := range []struct{ code, text, at string }{
		{"lua.const", "local n <const> = 1\ndo n = 2 end", "do |n"},
		{"lua.const", "local n <close> = open()\nn = 2", "\n|n"},
		{"lua.attribute", "local x <unknown> = 3", "|<unknown>"},
		{"lua.close", "local x <close>, y <close> = open(), open()", "y |<close>"},
		{"lua.break", "while ok do local function stop() break end end", "|break"},
		{"lua.vararg", "local function f() return ... end", "|..."},
		{"", "local function f(...) while ok do break end return ... end", ""},
		{"", "local n <const> = 1\ndo local n = 0; n = 2 end\nreturn n", ""},
		{"", "local a <close>, b <const> = open(), 3", ""},
		{"", "return ...", ""},
	} {
		if err := idx.Update(uri, []byte(tc.text)); err != nil {
			t.Fatal(err)
		}
		got := idx.Problems(uri)
		if tc.code == "" {
			if len(got) > 0 || idx.Partial(uri) {
				t.Errorf("unexpected diagnostics for %q: %+v", tc.text, got)
			}
		} else if len(got) != 1 || got[0].Code != tc.code || got[0].Range.Start != luaAt(t, tc.text, tc.at) || got[0].Source != "one-lsp" || got[0].Severity != 1 {
			t.Errorf("expected %s for %q: %+v", tc.code, tc.text, got)
		}
	}
	if err := idx.Update(uri, []byte(strings.Repeat("break\n", 100))); err != nil {
		t.Fatal(err)
	}
	if n := len(idx.Problems(uri)); n != 50 {
		t.Fatalf("diagnostic limit: %d", n)
	}
}

func TestLuaGlobalsAndReexports(t *testing.T) {
	const src = "file:///src/main.lua"
	const lib = "file:///src/lib.lua"
	const gateway = "file:///src/facade.lua"
	const api = `local methods = {}
function methods:scale(n) return n * 2 end
local function make() return setmetatable(allocate(), {__index=methods}) end
return {new=make}`
	const caller = `service.api = require("facade").spawn()
local m = service.api
return m:scale(7)`
	idx := New("/src")
	add := func(uri, text string) {
		t.Helper()
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if idx.Partial(uri) {
			t.Fatalf("partial: %q", text)
		}
	}
	add(lib, api)
	add(gateway, `return {spawn=require('lib').new}`)
	add(src, caller)
	at := luaAt(t, caller, ":|scale")
	got := idx.Definition(src, at)
	if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != luaAt(t, api, ":|scale") {
		t.Fatalf("re-exported factory: %v", got)
	}
	if got := idx.References(context.Background(), src, at, true); len(got) != 2 {
		t.Fatalf("references: %v", got)
	}
	add(src, "return Registry.scale(1)")
	add(gateway, "Registry = {}\nfunction Registry.scale(n) return n end")
	at = luaAt(t, "return Registry.scale(1)", ".|scale")
	if got := idx.Definition(src, at); len(got) != 1 || got[0].URI != gateway {
		t.Fatalf("global method: %v", got)
	}
	add(lib, "function Registry.scale(n) return 2 end")
	if got := idx.Definition(src, at); len(got) != 0 {
		t.Fatalf("ambiguous global: %v", got)
	}
	idx.Remove(lib)
	if got := idx.Definition(src, at); len(got) != 1 || got[0].URI != gateway {
		t.Fatalf("removed global: %v", got)
	}
	add(lib, `return require("facade")`)
	add(gateway, `return require("lib")`)
	add(src, `return require("facade").scale(1)`)
	if got := idx.Definition(src, luaAt(t, `return require("facade").scale(1)`, ".|scale")); len(got) != 0 {
		t.Fatalf("cycle: %v", got)
	}
}

func TestLuaScopesAndDynamicKeys(t *testing.T) {
	const src = "file:///src/loops.lua"
	const text = `local n = 1
for n = 1, n do print(n) end
repeat local i = n until i > 2
for _, value in ipairs(values) do print(value) end
local M = {nested={field=3}}
M.nested.field = 4
return M.nested.field, M["nested.field"], value, i`
	idx := New("/src")
	if err := idx.Update(src, []byte(text)); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"1, |n do":               "local |n",
		"print(|n)":              "for |n",
		"until |i":               "local |i",
		"print(|value)":          "_, |value",
		"return M.nested.|field": "nested={|field",
		`M["|nested.field"]`:     "",
		`"], |value`:             "",
		"value, |i":              "",
	} {
		defs := idx.Definition(src, luaAt(t, text, query))
		if want == "" {
			if len(defs) != 0 {
				t.Errorf("%q unexpectedly resolved: %v", query, defs)
			}
		} else if len(defs) != 1 || defs[0].Range.Start != luaAt(t, text, want) {
			t.Errorf("%q expected %q, got %v", query, want, defs)
		}
	}
}
