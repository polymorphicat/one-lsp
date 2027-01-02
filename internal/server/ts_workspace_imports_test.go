package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func scriptFolders(t *testing.T, pool *Pool, mode string, roots ...string) *session {
	t.Helper()
	s := &session{workspace: *memoryWorkspace(pool)}
	s.ctx = t.Context()
	t.Cleanup(s.close)
	var init params
	init.Options.IndexMode = mode
	init.Options.Languages = []string{"typescript", "javascript"}
	init.Options.DisableCache = true
	for _, root := range roots {
		init.WorkspaceFolders = append(init.WorkspaceFolders, struct {
			URI string `json:"uri"`
		}{fileURI(root)})
	}
	if _, err := s.initialize(init); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTypeScriptWorkspaceImports(t *testing.T) {
	const api = "export function format() { return 42 }\nexport class Entry {}"
	const use = "import {format, Entry} from '../lib/api';\nformat(); new Entry();"
	const local = "import {format, Entry} from './api';\nformat(); new Entry();"
	for _, tc := range []struct {
		mode string
		n    int
	}{{onDemand, 0}, {onDemand, 38}, {"preload", 0}} {
		t.Run(fmt.Sprint(tc.mode, tc.n), func(t *testing.T) {
			root := t.TempDir()
			folder := func(name string) string {
				dir := filepath.Join(root, name)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				tsGraphWriter(t, dir)("tsconfig.json", `{"include":["*.ts"]}`)
				return dir
			}
			lib, app, excluded := folder("lib"), folder("app"), folder("excluded")
			decl := tsGraphWriter(t, lib)("api.ts", api)
			write := tsGraphWriter(t, app)
			caller := write("consumer.ts", use)
			write("api.ts", api)
			write("unrelated.ts", local)
			write("unbound.ts", "function format() {} format()")
			tsGraphWriter(t, excluded)("other.ts", use)
			tsGraphWriter(t, excluded)("api.ts", api)
			outside := strings.Replace(use, "../lib/", "../excluded/", 1)
			unknown := write("excluded.ts", outside)
			for i := range tc.n {
				write(fmt.Sprintf("other%d.ts", i), "export const x=1")
			}
			pool := &Pool{}
			s := scriptFolders(t, pool, tc.mode, lib, app)
			onlyLib := scriptFolders(t, pool, tc.mode, lib)
			onlyApp := scriptFolders(t, pool, tc.mode, app)
			for _, name := range []string{"format", "Entry"} {
				target := tsPoint(decl, api, name)
				binding := tsPoint(caller, use, name)
				call := tsPoint(caller, use, name+"()")
				checkTSNavigation(t, s, "references", target, binding, call)
				checkTSNavigation(t, s, "definition", call, target)
				checkTSNavigation(t, s, "definition", binding, target)
				checkTSNavigation(t, s, "references", call, binding, call)
				checkTSNavigation(t, s, "definition", tsPoint(unknown, outside, name+"()"))
				checkTSNavigation(t, onlyLib, "references", target)
				checkTSNavigation(t, onlyApp, "definition", call)
				if sites := s.syntax.Definition(caller, call.at); len(sites) > 0 {
					t.Fatalf("read-only query changed the underlying index scope: %v", sites)
				}
			}
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: caller, Version: 1, Text: local}})
			checkTSNavigation(t, s, "references", tsPoint(decl, api, "format"))
			s.changeDocument("textDocument/didClose", params{Document: document{URI: caller}})
			checkTSNavigation(t, s, "references", tsPoint(decl, api, "format"), tsPoint(caller, use, "format"), tsPoint(caller, use, "format()"))
		})
	}
}

func TestJavaScriptWorkspaceReexports(t *testing.T) {
	root := t.TempDir()
	lib, app := filepath.Join(root, "lib"), filepath.Join(root, "app")
	for _, dir := range []string{lib, app} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const src = "export function render() {return 1}"
	const via = "export {render as show} from '../lib/fn.js'"
	const call = "import {show} from './barrel.js'; show()"
	decl := tsGraphWriter(t, lib)("fn.js", src)
	write := tsGraphWriter(t, app)
	barrel := write("barrel.js", via)
	caller := write("use.js", call)
	write("fn.js", src)
	write("ambiguous.js", "export * from './fn.js'; export * from '../lib/fn.js';")
	const collision = "import {render} from './ambiguous.js'; render()"
	wrong := write("wrong.js", collision)
	for i := range 40 {
		write(fmt.Sprintf("file%d.js", i), "export const format=1")
	}
	s := scriptFolders(t, &Pool{}, onDemand, lib, app)
	target := tsPoint(decl, src, "render")
	checkTSNavigation(t, s, "references", target, tsPoint(barrel, via, "render"), tsPoint(barrel, via, "show"), tsPoint(caller, call, "show"), tsPoint(caller, call, "show()"))
	checkTSNavigation(t, s, "definition", tsPoint(caller, call, "show()"), target)
	checkTSNavigation(t, s, "definition", tsPoint(wrong, collision, "render()"))
}
