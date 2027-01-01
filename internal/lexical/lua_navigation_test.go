package lexical

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
)

func TestLuaTableTypesAndOverrides(t *testing.T) {
	const base = `local Shape = {}
Shape.__index = Shape
function Shape:paint(n) return n end
return Shape`
	const child = `local Parent = require "pkg.shape"
local Square = setmetatable({}, {__index = Parent})
Square.__index = Square
function Square:paint(n) return n + 1 end
return Square`
	const sub = `local A = require "pkg.child"
local B = setmetatable({}, {__index=A})
function B:paint(n) return n + 2 end
return B`
	const main = `local brush = require "pkg.shape"
local alias = brush
local value = brush:paint(1)
return value + alias:paint(2)`
	files := []struct{ name, text string }{
		{"pkg/shape.lua", base}, {"pkg/child.lua", child}, {"pkg/sub.lua", sub}, {"main.lua", main},
		{"pkg/peer.lua", strings.ReplaceAll(child, "Square", "Peer")},
		{"pkg/inherit.lua", `local A=require "pkg.shape"; return setmetatable({}, {__index=A})`},
		{"pkg/notclass.lua", `local A=require "pkg.shape";local B={__index=A};function B:paint() end;return B`},
		{"pkg/other.lua", `local Other={} function Other:paint() end function Other:wipe() end return Other`},
		{"pkg/dynamic.lua", `local A=require "pkg.shape"; local B=setmetatable({}, {__index=function() return A end});function B:paint() end;return B`},
		{"pkg/noise.lua", strings.Replace(child, "pkg.shape", "pkg.other", 1)},
		{"pkg/missing.lua", strings.Replace(child, "pkg.shape", "external", 1)},
	}
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := indexcache.New(db)
	defer cache.Close()
	src := New("/old")
	for i, f := range files {
		uri := "file:///old/" + f.name
		if err := src.Update(uri, []byte(f.text)); err != nil {
			t.Fatal(err)
		}
		src.Save(uri, cache, indexcache.Key{byte(i)})
	}
	cache.Flush()
	relocated := New("/left", "/right")
	for _, root := range []string{"left", "right"} {
		for i, f := range files {
			if !relocated.Restore("file:///"+root+"/"+f.name, cache, indexcache.Key{byte(i)}) {
				t.Fatal("restore", f.name)
			}
		}
	}
	for _, test := range []struct {
		root string
		idx  *Index
	}{{"old", src}, {"left", relocated}, {"right", relocated}} {
		idx := test.idx
		root := "file:///" + test.root + "/"
		caller := root + "main.lua"
		parent := root + "pkg/shape.lua"
		decl := luaAt(t, base, "Shape:|paint")
		at := luaAt(t, main, "brush:|paint")
		for _, sym := range []string{"|brush:paint", "|alias:paint", "|pkg.shape"} {
			if got := idx.LuaTypeDefinition(caller, luaAt(t, main, sym), nil); len(got) != 1 || got[0].URI != parent || got[0].Range.Start != luaAt(t, base, "local |Shape") {
				t.Errorf("type %s: %v", sym, got)
			}
		}
		if got := idx.LuaTypeDefinition(caller, luaAt(t, main, "return |value"), nil); len(got) != 0 {
			t.Errorf("unknown scalar: %v", got)
		}
		if got := idx.Definition(caller, at); len(got) != 1 || got[0].URI != parent || got[0].Range.Start != decl {
			t.Errorf("binding: %v", got)
		}
		if got := idx.References(context.Background(), parent, decl, false); len(got) != 2 {
			t.Errorf("references: %v", got)
		}
		impl := idx.LuaImplementations(context.Background(), caller, at)
		var got []string
		for _, loc := range impl {
			got = append(got, strings.TrimPrefix(loc.URI, root))
		}
		if !slices.Equal(got, []string{"pkg/child.lua", "pkg/peer.lua", "pkg/sub.lua"}) {
			t.Errorf("overrides: %v", impl)
		}
		if direct := idx.LuaImplementations(context.Background(), parent, decl); !slices.Equal(direct, impl) {
			t.Errorf("base: %v", direct)
		}
		if derived := idx.LuaImplementations(context.Background(), root+"pkg/child.lua", luaAt(t, child, "Square:|paint")); len(derived) != 1 || derived[0].URI != root+"pkg/sub.lua" {
			t.Errorf("subclass: %v", derived)
		}
		if err := idx.Update(caller, []byte(strings.Replace(main, ":paint", ":wipe", 1))); err != nil {
			t.Fatal(err)
		}
		if len(idx.Definition(caller, at)) != 0 || len(idx.LuaImplementations(context.Background(), caller, at)) != 0 {
			t.Error("unrelated method escaped the imported module")
		}
		if err := idx.Update(caller, []byte(main)); err != nil {
			t.Fatal(err)
		}
		if err := idx.Update(root+"pkg/child.lua", []byte(strings.Replace(child, "pkg.shape", "pkg.other", 1))); err != nil {
			t.Fatal(err)
		}
		if changed := idx.LuaImplementations(context.Background(), caller, at); len(changed) != 1 || changed[0].URI != root+"pkg/peer.lua" {
			t.Errorf("stale parent: %v", changed)
		}
	}
}

func TestLuaTableAliasAndUnknownTypes(t *testing.T) {
	const uri = "file:///src/app.lua"
	const source = `local Item = {}
Item.__index = Item
function Item:send() end
local i=setmetatable({}, Item)
local alias=Item
local Derived=setmetatable({}, {__index=alias})
function Derived:send() end
local uncertain=Item
uncertain = get_value()
local dynamic = require(config.path)
local plain = require "external"
local cycle = require "loop"
local function use(alias) return alias:send() end
return i, alias, uncertain, dynamic, plain, cycle`
	idx := New("/src")
	for path, text := range map[string]string{uri: source, "file:///src/loop.lua": `return require "loop"`} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	for _, pattern := range []string{"return |i,", "i, |alias,"} {
		if got := idx.LuaTypeDefinition(uri, luaAt(t, source, pattern), nil); len(got) != 1 || got[0].Range.Start != luaAt(t, source, "local |Item") {
			t.Errorf("%s: %v", pattern, got)
		}
	}
	for _, pattern := range []string{"|uncertain,", "|dynamic,", "|plain,", "|cycle", "return |alias:send"} {
		if got := idx.LuaTypeDefinition(uri, luaAt(t, source, pattern), nil); len(got) != 0 {
			t.Errorf("%s: %v", pattern, got)
		}
	}
	if got := idx.LuaImplementations(context.Background(), uri, luaAt(t, source, "Item:|send")); len(got) != 1 || got[0].Range.Start != luaAt(t, source, "Derived:|send") {
		t.Errorf("local hierarchy: %v", got)
	}
}

func TestLuaTypeDefinitionLoadsOnlyReturnedModule(t *testing.T) {
	const caller = "file:///src/main.lua"
	const src = `local Service = require "facade"
local alias = Service
return alias`
	files := map[string]string{
		"/src/facade.lua":  `return require "service"`,
		"/src/service.lua": `local Service = {}; return Service`,
		"/src/noise.lua":   `local Service = {}; return Service`,
	}
	idx := New("/src")
	if err := idx.Update(caller, []byte(src)); err != nil {
		t.Fatal(err)
	}
	idx.SetManifest(func(path string) bool { _, ok := files[path]; return ok })
	var loaded []string
	load := func(path string) {
		loaded = append(loaded, path)
		if err := idx.Update("file://"+path, []byte(files[path])); err != nil {
			t.Fatal(err)
		}
	}
	got := idx.LuaTypeDefinition(caller, luaAt(t, src, "return |alias"), load)
	if len(got) != 1 || got[0].URI != "file:///src/service.lua" || !slices.Equal(loaded, []string{"/src/facade.lua", "/src/service.lua"}) {
		t.Fatalf("target %v with loads %v", got, loaded)
	}
}

func TestLuaInheritedFieldsRespectOverrides(t *testing.T) {
	const caller = "file:///src/main.lua"
	const parent = "file:///src/shared.lua"
	const child = "file:///src/child.lua"
	const src = `local child = require "child"
child:read()
child.tools:write()
return child.tools`
	idx := New("/src")
	for path, source := range map[string]string{
		parent: `local M={tools={}}; function M:read() end; function M.tools:write() end; return M`,
		child:  `local Base=require "shared"; local Child=setmetatable({}, {__index=Base}); Child.tools=42; return Child`,
		caller: src,
	} {
		if err := idx.Update(path, []byte(source)); err != nil {
			t.Fatal(err)
		}
	}
	if got := idx.Definition(caller, luaAt(t, src, "child:|read")); len(got) != 1 || got[0].URI != parent {
		t.Errorf("inherited method: %v", got)
	}
	if got := idx.Definition(caller, luaAt(t, src, "tools:|write")); len(got) != 0 {
		t.Errorf("shadowed method: %v", got)
	}
	if got := idx.LuaTypeDefinition(caller, luaAt(t, src, "return child.|tools"), nil); len(got) != 0 {
		t.Errorf("shadowed scalar: %v", got)
	}
}
