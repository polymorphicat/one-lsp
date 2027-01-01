package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestLuaConditionalModuleReturnAndRegistryRefresh(t *testing.T) {
	const main = "file:///src/use.lua"
	const legacy = "file:///src/engine/compat.lua"
	const next = "file:///src/engine/new.lua"
	const adapter = `-- optional implementation
if env.flags.new and _G.disabled ~= true then
  package.loaded["engine.new"] = nil
  return require("engine.new")
end
local api = {}
local function request() end
api.request = request
function api.other() end
return api`
	const modern = `local M = {}
function M:request(value) end
M.private = M.request
function M.request(value) return value end
return M`
	const caller = `local client = require "engine.compat"
local assert = assert
local function reload()
  client = assert(package.loaded["engine.compat"])
end
client.request(1)
client.other()
client.private()`
	idx := New("/src")
	files := map[string]string{legacy: adapter, next: modern, main: caller, "file:///src/noise.lua": modern}
	idx.SetManifest(func(path string) bool { return files["file://"+path] != "" })
	load := func(path string) {
		uri := "file://" + path
		if err := idx.Update(uri, []byte(files[uri])); err != nil {
			t.Fatal(err)
		}
	}
	load("/src/use.lua")
	at := luaAt(t, caller, "client.|request")
	idx.FollowImport("/src/use.lua", at, load)
	first := luaAt(t, adapter, "api.|request =")
	second := luaAt(t, modern, "function M.|request")
	got := idx.Definition(main, at)
	if len(got) != 2 || got[0].URI != legacy || got[0].Range.Start != first || got[1].URI != next || got[1].Range.Start != second {
		t.Fatalf("conditional API %v", got)
	}
	for _, loc := range got {
		refs := idx.References(context.Background(), loc.URI, loc.Range.Start, false)
		if len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start != at {
			t.Errorf("references from %v: %v", loc, refs)
		}
	}
	old := luaAt(t, modern, "M:|request")
	saved := idx.Definition(next, luaAt(t, modern, "private = M.|request"))
	if len(saved) != 1 || saved[0].Range.Start != old {
		t.Fatalf("saved method %v", saved)
	}
	if got := idx.Definition(main, luaAt(t, caller, "client.|other")); len(got) != 1 || got[0].URI != legacy {
		t.Errorf("only one declaration of other: %v", got)
	}
	if got := idx.Definition(main, luaAt(t, caller, "client.|private")); len(got) != 0 {
		t.Errorf("saved method is not a shared API: %v", got)
	}
	for _, prefix := range []string{
		"if false then return require('engine.new') end",
		"if enabled then return require(dynamic) end",
		"if enabled then package.loaded['other'] = nil; return require('engine.new') end",
		"if enabled then log(); return require('engine.new') end",
		"local require = custom; if enabled then return require('engine.new') end",
		"local function choose() if enabled then return require('engine.new') end end",
		"if enabled then return require('foreign') end",
	} {
		_, tail, _ := strings.Cut(adapter, "\nlocal api")
		if err := idx.Update(legacy, []byte(prefix+"\nlocal api"+tail)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(main, at); len(got) != 1 || got[0].URI != legacy {
			t.Errorf("unproven alternative %q: %v", prefix, got)
		}
	}
	if err := idx.Update(legacy, []byte(adapter)); err != nil {
		t.Fatal(err)
	}
	if restored := idx.Definition(main, at); !slices.Equal(restored, got) {
		t.Errorf("restored targets %v", restored)
	}
}

func TestLuaRegistryReadRequiresPriorExactImport(t *testing.T) {
	const main = "file:///src/main.lua"
	idx := New("/src")
	if err := idx.Update("file:///src/lib.lua", []byte("local M = {} function M.send() end return M")); err != nil {
		t.Fatal(err)
	}
	for _, setup := range []string{
		"local x",
		"local x = require 'other'",
		"local x = require 'lib'; local package = {}",
		"local x = require 'lib'; local assert = function() end",
		"local x = require 'lib'; local _ENV = {}",
		"local x = require 'lib'; package.loaded['lib'] = other",
		"local x = require 'lib'; package.loaded = {}",
		"local x = require 'lib'; x = other",
	} {
		src := setup + "\nx = assert(package.loaded['lib'])\nx.send()"
		if err := idx.Update(main, []byte(src)); err != nil {
			t.Fatal(err)
		}
		if got := idx.Definition(main, luaAt(t, src, "x.|send")); len(got) != 0 {
			t.Errorf("registry read %q: %v", setup, got)
		}
	}
}
