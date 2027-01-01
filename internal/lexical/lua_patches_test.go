package lexical

import (
	"context"
	"strings"
	"testing"
)

func TestLuaGuardedInstallerNeedsActivationAndMatchingConsumer(t *testing.T) {
	const setup = "file:///src/runtime/install.lua"
	const consumer = "file:///src/consumer.lua"
	const app = "file:///src/main.lua"
	const setupText = `return function()
  do
    if engine.options.mode == "render" then
      local original = engine.brush.draw
      local function ready(n) return original(n) end
      _G.engine.brush.draw = function(n)
        _G.engine.brush.draw = ready
        return ready(n)
      end
    end
  end
end`
	const start = `require("runtime.install")()`
	const use = `local engine = engine
local render = engine and engine.options.mode == "render"
if render then
  local other = require("engine.brush").other
end
local function run(n)
  return engine.brush.draw(n)
end
return run`
	at := luaAt(t, use, "brush.|draw")
	want := luaAt(t, setupText, "brush.|draw = function")
	idx := New("/src", "/test")
	update := func(uri, src string) {
		t.Helper()
		if err := idx.Update(uri, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	update(setup, setupText)
	update(consumer, use)
	update("file:///test/main.lua", start)
	update("file:///test/runtime/install.lua", setupText)
	if name := idx.LuaPatchInput("/src/consumer.lua", at); name != "install" {
		t.Fatalf("installer input %q", name)
	}
	for _, boot := range []string{
		"", `require("runtime.install")`, `require("other.install")()`,
		`if enabled then require("runtime.install")() end`,
		`local require = external; require("runtime.install")()`,
		`local function test() require("runtime.install")() end`,
	} {
		update(app, boot)
		if hit := idx.Definition(consumer, at); len(hit) != 0 {
			t.Errorf("unproven invocation %q: %v", boot, hit)
		}
	}
	update(app, start)
	check := func() {
		t.Helper()
		def := idx.Definition(consumer, at)
		if len(def) != 1 || def[0].URI != setup || def[0].Range.Start != want {
			t.Fatalf("verified installation %v", def)
		}
		refs := idx.References(context.Background(), setup, want, false)
		if len(refs) != 2 || refs[0].URI != consumer || refs[0].Range.Start != at || refs[1].URI != setup || refs[1].Range.Start != luaAt(t, setupText, "brush.|draw = ready") {
			t.Errorf("wrapper writes and reads %v", refs)
		}
	}
	check()
	for _, src := range []string{
		strings.Replace(use, `"render"`, `"print"`, 1),
		strings.Replace(use, "engine.options.mode", "engine.flags.mode", 1),
		strings.Replace(use, "engine.brush\"", "other.brush\"", 1),
		strings.Replace(use, "if render", "if unknown", 1),
		strings.Replace(use, "if render", "render = true; if render", 1),
		strings.Replace(use, "engine = engine", "engine = {}", 1),
		"return engine.brush.draw(n)",
		strings.Replace(use, "return engine.brush.draw(n)", "if not render then return engine.brush.draw(n) end", 1),
		strings.Replace(use, "return engine.brush.draw(n)", "if render then return nil else return engine.brush.draw(n) end", 1),
		strings.Replace(use, "return engine.brush.draw(n)", "if engine.options.mode == 'print' then return engine.brush.draw(n) end", 1),
	} {
		update(consumer, src)
		if hit := idx.Definition(consumer, luaAt(t, src, "brush.|draw")); len(hit) != 0 {
			t.Errorf("unverified consumer %s: %v", src, hit)
		}
	}
	update(consumer, use)
	for _, src := range []string{
		strings.Replace(setupText, "return ready(n)\n      end", "return ready(n)\n      end\n      _G.engine.brush.draw = other", 1),
		strings.Replace(setupText, "draw = ready", "other = ready", 1),
		strings.Replace(setupText, "return ready(n)", "return original(n)", 1),
		strings.Replace(setupText, "function(n)", "function(ready)", 1),
		strings.Replace(setupText, "return function()", "local function fake()", 1),
		strings.Replace(setupText, "if engine", "local engine = {}; if engine", 1),
		strings.Replace(setupText, "if engine", "local _G = {}; if engine", 1),
	} {
		update(setup, src)
		if hit := idx.Definition(consumer, at); len(hit) != 0 {
			t.Errorf("unverified installer %s: %v", src, hit)
		}
	}
	update(setup, setupText)
	check()
}

func TestLuaInstalledFactoryUsesItsOwnReturnedObject(t *testing.T) {
	const patch = "file:///src/decorate.lua"
	const install = "file:///src/bootstrap.lua"
	const caller = "file:///src/client.lua"
	const wrapper = `return function()
  local original = engine.device.open
  local function flush() end
  _G.engine.device.open = function(...)
    local dev = original(...)
    local saved = dev.flush
    dev.flush = flush
    return dev
  end
end`
	const calls = `local open = engine.device.open
local other = engine.archive.open
local cursor = assert(open())
local second = other()
cursor:flush()
second:flush()
cursor:read()`
	idx := New("/src")
	put := func(uri, text string) {
		t.Helper()
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	put(caller, calls)
	put(patch, wrapper)
	at := luaAt(t, calls, "cursor:|flush")
	if target := idx.Definition(caller, at); len(target) != 0 {
		t.Fatalf("no installation: %v", target)
	}
	if name := idx.LuaPatchInput("/src/client.lua", at); name != "decorate" {
		t.Fatalf("possible installer %q", name)
	}
	if name := idx.LookupName("/src/client.lua", at); name != "open" {
		t.Fatalf("factory search name %q", name)
	}
	put(install, `require("decorate")()`)
	got := idx.Definition(caller, at)
	if len(got) != 1 || got[0].URI != patch || got[0].Range.Start != luaAt(t, wrapper, "dev.|flush = flush") {
		t.Fatalf("wrapper %v", got)
	}
	uses := idx.References(context.Background(), patch, got[0].Range.Start, false)
	if len(uses) != 1 || uses[0].URI != caller || uses[0].Range.Start != at {
		t.Fatalf("uses %v", uses)
	}
	for _, drop := range []struct{ uri, text string }{{install, `require("decorate")()`}, {patch, wrapper}} {
		idx.Remove(drop.uri)
		if hit := idx.Definition(caller, at); len(hit) != 0 {
			t.Errorf("stale target after removing %s: %v", drop.uri, hit)
		}
		put(drop.uri, drop.text)
		if hit := idx.Definition(caller, at); len(hit) != 1 || hit[0] != got[0] {
			t.Errorf("restored %s: %v", drop.uri, hit)
		}
	}
	for _, q := range []string{"second:|flush", "cursor:|read"} {
		if got := idx.Definition(caller, luaAt(t, calls, q)); len(got) != 0 {
			t.Errorf("%s: %v", q, got)
		}
	}
	for _, src := range []string{
		strings.Replace(wrapper, "original = engine.device.open", "original = engine.archive.open", 1),
		strings.Replace(wrapper, "return dev", "return original(...)", 1),
		strings.Replace(wrapper, "dev.flush = flush", "if enabled then dev.flush = flush end", 1),
		strings.Replace(wrapper, "dev.flush = flush", "dev.flush = flush; dev.flush = other", 1),
		strings.Replace(wrapper, "dev.flush = flush", "dev.flush = flush; dev[key] = unknown", 1),
		strings.Replace(wrapper, "dev.flush = flush", "dev.flush = unknown", 1),
		strings.Replace(wrapper, "return function()", "local function fake()", 1),
		strings.Replace(wrapper, "local dev = original(...)", "local dev = engine.device.open(...)", 1),
	} {
		put(patch, src)
		if got := idx.Definition(caller, at); len(got) != 0 {
			t.Errorf("unsupported wrapper %s: %v", src, got)
		}
	}
}
