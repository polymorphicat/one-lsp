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
