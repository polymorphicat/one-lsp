package lexical

import "testing"

func TestLuaFactoryChoosesCallbackFromLiteralArgument(t *testing.T) {
	const src = `local A, B, C = 0x1, 2, 4
local function high() end
local function low() end
local function make(name,tag)
  local t = {}
  if tag < C then
    if tag == B then
      t.run = high
    else
      t.run = low
    end
  else
    t.other = high
  end
  return t
end
local M = {}
function M:low() return make("item", A) end
function M:high() return make("item", --[[tag]] 0x2) end
function M:out() return make("item", C) end
function M:unknown(n) return make("item", n) end
function M:shadow(A) return make("item", A) end
local tag = 2
tag = 1
function M:mutated() return make("item", tag) end
return M`
	const main = `local f = require "factory"
f:low():run()
f:high():run()
f:out():run()
f:unknown():run()
f:shadow():run()
f:mutated():run()`
	const factory = "file:///src/factory.lua"
	const use = "file:///src/use.lua"
	idx := New("/src")
	for path, text := range map[string]string{factory: src, use: main} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for key, method := range map[string]string{"low": "|run = low", "high": "|run = high", "out": "", "unknown": "", "shadow": "", "mutated": ""} {
		actual := idx.Definition(use, luaAt(t, main, key+"():|run"))
		if method == "" {
			if len(actual) != 0 {
				t.Errorf("uncertain %s: %v", key, actual)
			}
		} else if len(actual) != 1 || actual[0].URI != factory || actual[0].Range.Start != luaAt(t, src, method) {
			t.Errorf("%s: %v", key, actual)
		}
	}
}

func TestLuaFactoryMutableGuardIsNotAConstant(t *testing.T) {
	const src = `local threshold = 1
local function first() end
local function second() end
local function build(kind)
 local item = {}
 if kind == threshold then
    item.read = first
 else
    item.read = second
 end
 return item
end
threshold = 2
local t = build(1)
t.read()`
	const uri = "file:///src/test.lua"
	idx := New("/src")
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(uri, luaAt(t, src, "t.|read()")); len(got) != 0 {
		t.Errorf("mutable condition: %v", got)
	}
}
