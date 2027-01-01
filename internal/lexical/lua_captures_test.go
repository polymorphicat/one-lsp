package lexical

import (
	"context"
	"strings"
	"testing"
)

func TestLuaCapturedReceiverAfterAssignment(t *testing.T) {
	const provider = `local Store={}
local mt={__index=Store}
function Store.new() return setmetatable({},mt) end
function Store:drop() end
return Store`
	const module = "file:///src/store.lua"
	const caller = "file:///src/controller.lua"
	const boot = "file:///src/boot.lua"
	const code = `local app = app
local ipairs = ipairs
local cache
local function consume()
  cache:drop("a")
  cache:drop("b")
end
local handlers = {{"source","event",consume}}
local function register()
  for _,row in ipairs(handlers) do
    local fn=row[3]
    events.register(fn)
  end
end
local function setup()
  cache = app.storage
  register()
end
local function replace(f)
  register = f
end
return {setup=setup, replace=replace}`
	const store = `app.storage = require("store").new()`
	idx := New("/src")
	for path, src := range map[string]string{module: provider, boot: store, "file:///src/noise.lua": `local Other = {}; function Other:drop() end; return Other`} {
		if err := idx.Update(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, src string, want bool) {
		t.Helper()
		if err := idx.Update(caller, []byte(src)); err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{`cache:|drop("a")`, `cache:|drop("b")`} {
			got := idx.Definition(caller, luaAt(t, src, marker))
			if want {
				if len(got) != 1 || got[0].URI != module || got[0].Range.Start != luaAt(t, provider, "Store:|drop") {
					t.Errorf("%s %s: %v", name, marker, got)
				}
			} else if len(got) != 0 {
				t.Errorf("%s %s: %v", name, marker, got)
			}
		}
		refs := idx.References(context.Background(), module, luaAt(t, provider, "Store:|drop"), false)
		if want && (len(refs) != 2 || refs[0].URI != caller || refs[1].URI != caller) || !want && len(refs) != 0 {
			t.Errorf("%s references: %v", name, refs)
		}
	}
	check("private list", code, true)
	start, end := strings.Index(code, "local handlers"), strings.Index(code, "local function setup")
	direct := code[:start] + strings.Replace(code[end:], "  register()", "  events.register(consume)", 1)
	check("direct", direct, true)
	for _, tc := range []struct{ name, from, to string }{
		{"early registration", "cache = app.storage\n  register()", "register()\n  cache = app.storage"},
		{"conditional initialization", "cache = app.storage", "if enabled then cache = app.storage end"},
		{"other write", "register = f", "register = f\n  cache = f"},
		{"callback escaped", "local handlers", "publish(consume)\nlocal handlers"},
		{"handler table escaped", "local function register()", "expose(handlers)\nlocal function register()"},
		{"registrar escaped", "local function setup()", "local alias = register\nlocal function setup()"},
		{"shadowing argument", "function consume()", "function consume(cache)"},
		{"shadowing local", "cache = app.storage", "local cache = app.storage"},
		{"initial value", "local cache\n", "local cache = other\n"},
		{"shadowed source", "function setup()", "function setup(app)"},
		{"changed source", "local function setup()", "app = other\nlocal function setup()"},
		{"dynamic source", "app.storage", "app[key]"},
		{"receiver escaped", "cache = app.storage", "cache = app.storage\n  save(cache)"},
	} {
		check(tc.name, strings.Replace(code, tc.from, tc.to, 1), false)
	}
}
