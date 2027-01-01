package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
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

func TestLuaHelperCapturesSingleModuleAssignment(t *testing.T) {
	const lib = "file:///src/parts/tool.lua"
	const main = "file:///src/test.lua"
	const module = "local Api = {}; function Api.draw(n) return n end; return Api"
	const src = `local a, tool, b
local function make(n)
  return tool.draw(n)
end
group("tools", function()
  prepare(function()
    package.loaded["other"] = nil
    tool = require "parts.tool"
  end)
  group("actions", function()
    run("first", function() make(1) end)
    run("second", function() make(2) end)
  end)
end)`
	idx := New("/src")
	for _, name := range []string{lib, "file:///src/other.lua"} {
		if err := idx.Update(name, []byte(module)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, code string, want bool) {
		t.Helper()
		if err := idx.Update(main, []byte(code)); err != nil || idx.Partial(main) {
			t.Fatalf("%s: %v", name, err)
		}
		at := luaAt(t, code, "tool.|draw(n)")
		dest := luaAt(t, module, "Api.|draw")
		got := idx.Definition(main, at)
		refs := idx.References(t.Context(), lib, dest, false)
		if want {
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != dest ||
				len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start != at {
				t.Errorf("%s: definition %v references %v", name, got, refs)
			}
		} else if len(got) != 0 || slices.ContainsFunc(refs, func(r protocol.Location) bool {
			return r.URI == main && r.Range.Start == at
		}) {
			t.Errorf("%s: definition %v references %v", name, got, refs)
		}
	}
	check("single assignment", src, true)
	check("loader alias", "local require = require\n"+src, true)
	check("fallback loader", "local require = pick() or require\n"+src, false)
	check("package rebound", src+"\n_G.package = custom", false)
	check("loader rebound", "local require = require\n"+src+"\nrequire = load()", false)
	check("global loader rebound", src+"\n_G.require = custom", false)
	check("changed preload", src+"\npackage.preload['parts.tool'] = custom", false)
	check("other slot", strings.Replace(src, "tool = require", "a = require", 1), false)
	for _, tc := range []struct{ name, from, to string }{
		{"already initialized", "local a, tool, b", "local a, tool, b = nil, unknown()"},
		{"shadowed read", "function make(n)", "function make(n,tool)"},
		{"shadowed write", "tool = require", "local tool = require"},
		{"shadowed loader", "prepare(function()", "prepare(function(require)"},
		{"shadowed registrar", "group(\"tools\"", "local prepare = getRegistrar(); group(\"tools\""},
		{"substituted registrar", "run(\"first\"", "local run = getRegistrar(); run(\"first\""},
		{"conditional", "tool = require \"parts.tool\"", "if flag then tool = require 'parts.tool' end"},
		{"dynamic", "require \"parts.tool\"", "require(name)"},
		{"escaped receiver", "make(2)", "send(tool); make(2)"},
		{"receiver overwrite", "make(2)", "make(2); tool = require 'other'"},
		{"field overwritten", "make(2)", "tool.draw = replacement; make(2)"},
		{"registry overwritten", "package.loaded[\"other\"] = nil", "package.loaded['parts.tool'] = replacement"},
		{"dynamic module overwrite", "package.loaded[\"other\"] = nil", "package.loaded[key] = replacement"},
		{"indirect overwrite", "make(2)", "local alt=require('parts.tool'); alt.draw = replacement; make(2)"},
		{"early caller", "prepare(function()", "run('early', function() make(3) end); prepare(function()"},
		{"direct invocation", "group(\"actions\",", "make(3); group(\"actions\","},
		{"helper passed out", "make(1)", "runAnother(make)"},
		{"helper rebound", "make(1)", "make = other"},
		{"dynamic callback", "run(\"first\"", "choose()(\"first\""},
		{"unrelated registration", "prepare(function()", "options.prepare(function()"},
	} {
		check(tc.name, strings.Replace(src, tc.from, tc.to, 1), false)
	}
	check("restored", src, true)
}

func TestLuaPrivateHelperRequiresConsistentGlobalArgument(t *testing.T) {
	const main = "file:///src/resolve.lua"
	const lib = "file:///src/store.lua"
	const service = "-- @function app.store.fetch\nlocal function fetch() end"
	const src = `local Reader = {}
local function resolve(ctx, value)
  local got = ctx.store.fetch(value)
  if not got then ctx.log.warn(value) end
  return got
end
function Reader:visit(rows)
  local snapshot = app
  for _, row in pairs(rows) do
    if row.flag then resolve(snapshot, row.key)
    else resolve(snapshot, row.other) end
  end
end
return Reader`
	idx := New("/src")
	check := func(name, code string, want bool) {
		t.Helper()
		if err := idx.Update(main, []byte(code)); err != nil || idx.Partial(main) {
			t.Fatalf("%s: %v", name, err)
		}
		at := luaAt(t, code, "ctx.store.|fetch(value)")
		dest := luaAt(t, service, "function |fetch")
		got := idx.Definition(main, at)
		refs := idx.References(t.Context(), lib, dest, false)
		if want {
			if len(got) != 1 || got[0].URI != lib || got[0].Range.Start != dest ||
				len(refs) != 1 || refs[0].URI != main || refs[0].Range.Start != at {
				t.Errorf("%s: definition %v references %v", name, got, refs)
			}
		} else if len(got) != 0 || len(refs) != 0 {
			t.Errorf("%s: definition %v references %v", name, got, refs)
		}
	}
	for file, text := range map[string]string{lib: service, "file:///src/other.lua": strings.Replace(service, "app.", "other.", 1)} {
		if err := idx.Update(file, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	check("two calls", src, true)
	check("shared snapshot", strings.Replace(src, "for _, row", strings.Repeat("resolve(snapshot, 1)\n  ", 20)+"for _, row", 1), true)
	check("guarded reads", strings.Replace(src, "for _, row", "if snapshot and snapshot.settings then flag = snapshot.settings.role ~= 'offline' end; for _, row", 1), true)
	check("same direct global", strings.Replace(src, "resolve(snapshot, row.key)", "resolve(app, row.key)", 1), true)
	for _, tc := range []struct{ name, from, to string }{
		{"mixed roots", "resolve(snapshot, row.key)", "resolve(other, row.key)"},
		{"argument missing", "resolve(snapshot, row.key)", "resolve()"},
		{"computed", "resolve(snapshot, row.key)", "resolve(load(), row.key)"},
		{"parameter shadow", "visit(rows)", "visit(rows, app)"},
		{"parameter reassigned", "local got =", "ctx = unknown(); local got ="},
		{"parameter escapes", "local got =", "send(ctx); local got ="},
		{"callback escapes", "return Reader", "register(resolve); return Reader"},
		{"rebound helper", "return Reader", "resolve = load(); return Reader"},
		{"dynamic argument", "local snapshot = app", "local snapshot = source() or app"},
		{"source reassigned", "for _, row", "snapshot = user(); for _, row"},
		{"returned receiver", "return got", "return ctx"},
		{"overwritten member", "for _, row", "snapshot.store = source(); for _, row"},
		{"alias passed out", "for _, row", "modify(snapshot); for _, row"},
		{"alias stored", "for _, row", "self.saved = snapshot; for _, row"},
		{"cross-call shadow", "else resolve", "else local snapshot = other; resolve"},
		{"helper returned", "return Reader", "return resolve"},
		{"field write", "return got", "ctx.store.fetch = new; return got"},
		{"dynamic environment", "visit(rows)", "visit(rows, _ENV)"},
		{"public helper", "local function resolve", "function resolve"},
	} {
		check(tc.name, strings.Replace(src, tc.from, tc.to, 1), false)
	}
	idx.Remove(lib)
	check("removed", src, false)
	if err := idx.Update(lib, []byte(service)); err != nil {
		t.Fatal(err)
	}
	check("restored", src, true)
}
