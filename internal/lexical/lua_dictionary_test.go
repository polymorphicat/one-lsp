package lexical

import (
	"context"
	"strings"
	"testing"
)

func TestLuaSingleEntryDictionaryUsesOnlyLiteralMethodOwners(t *testing.T) {
	const lib = "file:///src/providers.lua"
	const caller = "file:///src/worker.lua"
	const source = `local fmt = string.format
return {sole = {render = function(x) return fmt("%s", x) end, clear=function() end}}`
	const use = `local providers=require("providers")
local cfg = engine.settings
local active = providers[cfg.backend]
active.render(1)`
	idx := New("/src")
	put := func(uri, text string) {
		t.Helper()
		if err := idx.Update(uri, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	put(caller, use)
	put(lib, source)
	put("file:///src/unrelated.lua", source)
	at := luaAt(t, use, "active.|render")
	atSource := luaAt(t, source, "sole = {|render")
	hit := idx.Definition(caller, at)
	if len(hit) != 1 || hit[0].URI != lib || hit[0].Range.Start != atSource {
		t.Fatalf("single possible entry %v", hit)
	}
	refs := idx.References(context.Background(), lib, atSource, false)
	if len(refs) != 1 || refs[0].URI != caller || refs[0].Range.Start != at {
		t.Fatalf("reverse binding %v", refs)
	}
	for _, src := range []string{
		"return {a={render=function() end}, b={render=function() end}}",
		"return {a={render=function() end}, b={}}",
		"return {a={render=function() end, [key]=other}}",
		"return {[key]={render=function() end}}",
		"return {a={render=function() end,render=function() end}}",
		"return setmetatable({a={render=function() end}},meta)",
		"if mode then return external end return {a={render=function() end}}",
	} {
		put(lib, src)
		if got := idx.Definition(caller, at); len(got) != 0 {
			t.Errorf("open dictionary %s: %v", src, got)
		}
	}
	put(lib, source)
	for _, src := range []string{
		strings.Replace(use, "engine.settings", `{backend = "other"}`, 1),
		strings.Replace(use, "cfg.backend", `"other"`, 1),
		strings.Replace(use, "cfg.backend", "unknown()", 1),
		strings.Replace(use, "providers[cfg", "unbound[cfg", 1),
		use + "\nproviders.extra = another",
		use + "\nproviders.sole.render = other",
		use + "\nlocal p = providers; p[key] = other",
	} {
		put(caller, src)
		if got := idx.Definition(caller, luaAt(t, src, "active.|render")); len(got) != 0 {
			t.Errorf("unproved caller %s: %v", src, got)
		}
	}
}
