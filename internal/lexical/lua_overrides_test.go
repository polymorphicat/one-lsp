package lexical

import (
	"context"
	"testing"
)

func TestLuaImportedFactoryResultOverrides(t *testing.T) {
	const lib = "file:///src/lib.lua"
	const factory = `local X = {}
X.__index = X
function X:new() return setmetatable({}, X) end
function X:draw() end
function X:erase() end
return X`
	const red = "file:///src/red.lua"
	const code = `local Pen = require "lib"
local red, blue = Pen:new(), Pen:new()
local alias = red
function red:draw() self:erase() end
alias:draw()
blue:draw()
return red`
	const main = "file:///src/main.lua"
	const use = `local pen = require "red"
pen:draw()
pen:erase()
pen:paint()`
	idx := New("/src")
	for path, text := range map[string]string{lib: factory, red: code, main: use} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []struct{ uri, text, pat, target, src, method string }{
		{red, code, "red:|draw", red, code, "red:|draw"},
		{red, code, "alias:|draw", red, code, "red:|draw"},
		{red, code, "blue:|draw", lib, factory, "X:|draw"},
		{red, code, "self:|erase", lib, factory, "X:|erase"},
		{main, use, "pen:|draw", red, code, "red:|draw"},
		{main, use, "pen:|erase", lib, factory, "X:|erase"},
	} {
		got := idx.Definition(q.uri, luaAt(t, q.text, q.pat))
		if len(got) != 1 || got[0].URI != q.target || got[0].Range.Start != luaAt(t, q.src, q.method) {
			t.Errorf("%s: %v", q.pat, got)
		}
	}
	if got := idx.Definition(main, luaAt(t, use, "pen:|paint")); len(got) != 0 {
		t.Fatalf("unknown: %v", got)
	}
}

func TestLuaCallbackMemberWriteIsNotGlobalDeclaration(t *testing.T) {
	const lib = "file:///src/app.lua"
	const src = `return function() _G.api.active = function() end end`
	const mock = "file:///src/fixture.lua"
	const callback = `if config.cli then
  api.cli = function() return true end
end
local function reset()
  _G.api.missing = function() end
end
register(function()
  reset()
  _G.api.active = function() return false end
  _G.api.missing = function() return false end
end)`
	const main = "file:///src/main.lua"
	const use = `api.active()
api.missing()
api.cli()`
	idx := New("/src")
	for path, text := range map[string]string{lib: src, mock: callback, main: use} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	at := luaAt(t, use, "api.|active")
	if got := idx.Definition(main, at); len(got) != 1 || got[0].URI != lib || got[0].Range.Start != luaAt(t, src, "api.|active") {
		t.Errorf("active %v", got)
	}
	if got := idx.Definition(main, luaAt(t, use, "api.|missing")); len(got) != 0 {
		t.Errorf("missing %v", got)
	}
	if got := idx.Definition(main, luaAt(t, use, "api.|cli")); len(got) != 0 {
		t.Errorf("unconfirmed global patch %v", got)
	}
	if got := idx.References(context.Background(), main, at, false); len(got) != 2 {
		t.Errorf("references %v", got)
	}
}
