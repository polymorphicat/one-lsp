package lexical

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestLuaConditionalMethodTargets(t *testing.T) {
	const lib = "file:///src/lib.lua"
	const src = `local Network = {}
if http then
  -- @function api.response.finish
  function Network:finish() end
  function Network:send() self:finish() end
else
  function Network:finish() end
  function Network:forward() self:finish() end
end
local format
-- @function api.log.format

if http then
  function format() return "http" end
else
  function format() return "stream" end
end
Network.format = format
-- @function api.request.set
Network.set = function(name) end
-- @function api.request.unrelated
Network.clear = function(name) end
return Network`
	const main = "file:///src/app.lua"
	const code = `local lib=require "lib"
lib:finish()
api.response.finish()
api.log.format()
api.request.set()
api.request.unrelated()
api.request.clear()`
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	idx := New("/src")
	if err := idx.Update(lib, []byte(src)); err != nil {
		t.Fatal(err)
	}
	idx.Save(lib, cache, indexcache.Key{1})
	cache.Flush()
	restore := New("/src")
	if !restore.Restore(lib, cache, indexcache.Key{1}) {
		t.Fatal("restore")
	}
	for _, x := range []*Index{idx, restore} {
		if err := x.Update(main, []byte(code)); err != nil {
			t.Fatal(err)
		}
		check := func(uri string, at protocol.Position, want ...protocol.Position) {
			t.Helper()
			got := x.Definition(uri, at)
			if len(got) != len(want) {
				t.Errorf("%s %v: got %v want %v", uri, at, got, want)
				return
			}
			for j, loc := range got {
				if loc.URI != lib || loc.Range.Start != want[j] {
					t.Errorf("%v: got %v want %v", at, got, want)
				}
			}
		}
		h := luaAt(t, src, "function Network:|finish()")
		s := luaAt(t, src, "else\n  function Network:|finish")
		check(lib, luaAt(t, src, "send() self:|finish"), h)
		check(lib, luaAt(t, src, "forward() self:|finish"), s)
		check(main, luaAt(t, code, "lib:|finish"), h, s)
		check(main, luaAt(t, code, "response.|finish"), h)
		check(main, luaAt(t, code, "log.|format"), luaAt(t, src, "function |format() return \"http"), luaAt(t, src, "function |format() return \"stream"))
		check(main, luaAt(t, code, "request.|set"), luaAt(t, src, "Network.|set"))
		check(main, luaAt(t, code, "request.|unrelated"))
		check(main, luaAt(t, code, "request.|clear"))
	}
}

func TestLuaPairsOverImportedTable(t *testing.T) {
	const src = `local items = {
  a = { old = { migrate = function() end }},
  b = { old = { migrate = function() end }},
  c = { other = { migrate = function() end }},
  d = { deep = { old = { migrate = function() end }}},
}
local noise = {a = { old = { migrate = function() end }}}
return {items = items, noise = noise}`
	const code = `local config = require "config"
for key, v in pairs(config.items) do
  local old = v.old
  if old and old.migrate then old.migrate() end
  key.old.migrate()
end
local function disabled(pairs)
  for k,v in pairs(config.items) do v.old.migrate() end
end
for k,v in pairs(missing.items) do v.old.migrate() end
for k,v in pairs(config.items), other do v.old.migrate() end
local iterator = pairs(config.items)
for k,v in iterator do v.old.migrate() end`
	const main = "file:///src/main.lua"
	const lib = "file:///src/config.lua"
	idx := New("/src")
	for path, text := range map[string]string{lib: src, main: code, "file:///other/config.lua": src} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	hits := idx.Definition(main, luaAt(t, code, "then old.|migrate"))
	if len(hits) != 2 || hits[0].URI != lib || hits[0].Range.Start != luaAt(t, src, "a = { old = { |migrate") || hits[1].URI != lib || hits[1].Range.Start != luaAt(t, src, "b = { old = { |migrate") {
		t.Fatalf("pairs targets %v", hits)
	}
	for _, p := range []string{"key.old.|migrate", "config.items) do v.old.|migrate", "missing.items) do v.old.|migrate", "other do v.old.|migrate", "iterator do v.old.|migrate"} {
		if got := idx.Definition(main, luaAt(t, code, p)); len(got) != 0 {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestLuaIncompleteConditionalDoesNotCreateASet(t *testing.T) {
	const src = `local T = {}
if a then
  if b then function T:call() end end
else
  function T:call() end
end
if a then function T:lookup() end
elseif b then function T:lookup() end
else function T:lookup() end end
local format
-- @function api.log.format
if a then
  function format() end
else
  local function format() end
end
T:call()
T:lookup()
api.log.format()`
	const uri = "file:///src/lib.lua"
	idx := New("/src")
	if err := idx.Update(uri, []byte(src)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []string{"end\nT:|call", "call()\nT:|lookup"} {
		if got := idx.Definition(uri, luaAt(t, src, test)); len(got) > 1 {
			t.Errorf("%s: %v", test, got)
		}
	}
	if got := idx.Definition(uri, luaAt(t, src, "api.log.|format()")); len(got) != 0 {
		t.Fatalf("local shadows public branch: %v", got)
	}
}
