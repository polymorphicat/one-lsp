package lexical

import (
	"context"
	"testing"
)

func TestLuaExplicitGlobalTable(t *testing.T) {
	const (
		api    = "file:///src/pkg/api.lua"
		caller = "file:///src/main.lua"
		doc    = "-- @function service.response.send\nlocal function send() end"
		code   = `local service = _G.service
local root = _G
local response = root["service"].response
service.response.send()
response:send()
_G.service.response["send"]()
local function f(service) return service.response.send() end
local function g(_G) return _G.service.response.send() end
local function h(_ENV) return _G.service.response.send() end
local function i(key) return _G[key].response.send() end
do local _G = {}; _G.service.response.send() end
do local _G = { service = { response = { send = print } } }; _G.service.response.send() end
_G.other.response.send()`
	)
	idx := New("/src")
	for path, text := range map[string]string{api: doc, caller: code} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	want := luaAt(t, doc, "function |send")
	for _, pattern := range []string{"service.response.|send()", "response:|send", `response["|send`} {
		if got := idx.Definition(caller, luaAt(t, code, pattern)); len(got) != 1 || got[0].URI != api || got[0].Range.Start != want {
			t.Errorf("%s: %v", pattern, got)
		}
	}
	for _, pattern := range []string{"f(service) return service.response.|send", "g(_G) return _G.service.response.|send", "h(_ENV) return _G.service.response.|send", "[key].response.|send", "{}; _G.service.response.|send", "other.response.|send"} {
		if got := idx.Definition(caller, luaAt(t, code, pattern)); len(got) != 0 {
			t.Errorf("%s: %v", pattern, got)
		}
	}
	if got := idx.Definition(caller, luaAt(t, code, "} }; _G.service.response.|send")); len(got) != 1 || got[0].URI != caller || got[0].Range.Start != luaAt(t, code, "{ |send = print") {
		t.Errorf("private table: %v", got)
	}
	if got := idx.References(context.Background(), api, want, false); len(got) != 3 {
		t.Errorf("global references: %v", got)
	}
	if err := idx.Update("file:///src/duplicate.lua", []byte(doc)); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(caller, luaAt(t, code, "response:|send")); len(got) != 0 {
		t.Errorf("ambiguous namespace: %v", got)
	}
}

func TestLuaInitializedGlobalTable(t *testing.T) {
	const (
		docURI = "file:///src/docs.lua"
		libURI = "file:///src/lib.lua"
		useURI = "file:///src/app/run.lua"
		lib    = `local M = {}
local api = require "bootstrap"
function M.new() return { built_in = function() end } end
function M.init_api(self) api.new(self) end
function M.init_noop(self) end
function M.init_other(self, other) api.new(other) end
function M.init_shadow(self) local self = {}; api.new(self) end
function M.init_unknown(self) api.unknown(self) end
return M`
		doc   = "-- @function service.api.run\nlocal function run() end\n-- @function service.built_in\nlocal function built_in() end"
		start = `local lib = require "lib"; _G.service = lib.new(); `
		init  = `lib.init_api(service); `
		use   = `local o = _G.service.api; return o.run()`
	)
	for _, test := range []struct{ title, source, want string }{
		{"initialized", start + init + use, docURI},
		{"explicit argument", start + "lib.init_api(_G.service); " + use, docURI},
		{"concrete member", start + init + "return _G.service.built_in()", libURI},
		{"no initializer", start + use, ""},
		{"no exported initializer", start + "lib.init_fake(service); " + use, ""},
		{"empty initializer", start + "lib.init_noop(service); " + use, ""},
		{"different argument", start + "lib.init_other(service, {}); " + use, ""},
		{"shadow inside initializer", start + "lib.init_shadow(service); " + use, ""},
		{"absent delegate", start + "lib.init_unknown(service); " + use, ""},
		{"different initializer", start + "require('other').init_api(service); " + use, ""},
		{"unresolved constructor", "local lib=require 'absent'; _G.service=lib.new(); " + init + use, ""},
		{"shadowed argument", start + "local service = {}; " + init + use, ""},
		{"conditional initializer", start + "if ok then lib.init_api(service) end; " + use, ""},
		{"unknown assignment", "_G.service=unknown(); " + use, ""},
		{"unrelated external module", "local service = require 'cjson'; return service.api.run()", ""},
		{"externally assigned", "_G.service=require 'cjson'; " + use, ""},
		{"external alias", "local cjson = require 'cjson'; return cjson.encode()", ""},
	} {
		t.Run(test.title, func(t *testing.T) {
			idx := New("/src")
			for path, text := range map[string]string{
				docURI: doc, libURI: lib, useURI: test.source,
				"file:///src/bootstrap.lua": "local M={} function M.new(self) self.api = require('docs') end return M",
				"file:///src/other.lua":     lib, "file:///src/pkg/cjson.lua": "return { encode = print }",
			} {
				if err := idx.Update(path, []byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			pattern := ".|run()"
			if test.want == libURI {
				pattern = ".|built_in()"
			} else if test.title == "external alias" {
				pattern = ".|encode()"
			}
			got := idx.Definition(useURI, luaAt(t, test.source, pattern))
			if test.want == "" {
				if len(got) != 0 {
					t.Errorf("unexpected target: %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].URI != test.want {
				t.Fatalf("wrong target: %v", got)
			}
			if refs := idx.References(context.Background(), test.want, got[0].Range.Start, false); len(refs) != 1 || refs[0].URI != useURI {
				t.Errorf("references: %v", refs)
			}
		})
	}
}

func TestLuaGlobalFactoryMemberUsesTheInstalledReceiver(t *testing.T) {
	const client = "file:///src/client.lua"
	const factory = "file:///src/loader.lua"
	const caller = "file:///src/main.lua"
	const boot = "file:///src/boot.lua"
	const mod = `local M={}
local mt={__index=M}
function M.new() return setmetatable({},mt) end
function M:get() end
return M`
	const read = `local app = _G.app
app.cache:get()
app.unknown:get()
local function test(app) app.cache:get() end
app.missing:get()
app.optional:get()`
	const bootstrap = `local l=require "loader"
local cache=l.open()
app.cache=cache
app.unknown=require("external").open()
if enabled then
  app.optional=l.open()
end
if app.optional then app.optional:get() end`
	idx := New("/src")
	for path, text := range map[string]string{
		client: mod, caller: read,
		boot: bootstrap,
		factory: `local M={}
local client=require "client"
function M.open() return client.new() end
return M`,
		"file:///src/noise.lua": `local cache={}
function cache:get() end
return cache`,
		"file:///src/session.lua": `register(function()
  local app = {}
  _G.app = app
  app.cache = {get = function() end}
  app.cache:get()
end)`,
	} {
		if err := idx.Update(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if got := idx.Definition(boot, luaAt(t, bootstrap, "app.optional:|get")); len(got) != 1 || got[0].URI != client || got[0].Range.Start != luaAt(t, mod, "M:|get()") {
		t.Errorf("conditional factory: %v", got)
	}
	at := luaAt(t, read, "app.cache:|get()")
	if got := idx.Definition(caller, at); len(got) != 1 || got[0].URI != client || got[0].Range.Start != luaAt(t, mod, "M:|get()") {
		t.Errorf("installed %v", got)
	}
	for _, p := range []string{"test(app) app.cache:|get", "app.missing:|get", "app.unknown:|get", "app.optional:|get"} {
		if got := idx.Definition(caller, luaAt(t, read, p)); len(got) != 0 {
			t.Errorf("%s: %v", p, got)
		}
	}
	if err := idx.Update("file:///src/second.lua", []byte(`app.cache = require("client").new()`)); err != nil {
		t.Fatal(err)
	}
	if got := idx.Definition(caller, at); len(got) != 0 {
		t.Fatalf("conflicting installations: %v", got)
	}
}
