package tsbridge

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/internal/vfs/vfstest"
)

func TestDirectoryIndexMatchesManifest(t *testing.T) {
	for _, root := range []string{"/", "C:/"} {
		files := map[string]string{
			root + "src/model/a.ts": "",
			root + "src/model/b.ts": "",
			root + "src/test/c.ts":  "",
			root + "src/app.ts":     "",
			root + "tsconfig.json":  "",
		}
		base := vfstest.FromMap(files, true)
		view := &overlay{FileSet: NewFileSet(files)}
		for _, d := range []string{"", "src", "src/model", "src/test", "missing"} {
			want, got := base.GetAccessibleEntries(root+d), view.GetAccessibleEntries(root+d)
			if !slices.Equal(want.Files, got.Files) || !slices.Equal(want.Directories, got.Directories) {
				t.Errorf("%s: got %v, want %v", root+d, got, want)
			}
		}
	}
}

func TestOverlayOnlyReadsExactSubmittedNames(t *testing.T) {
	for _, root := range []string{"/project/", "C:/project/"} {
		names := map[string]string{root + "src/item.ts": "", root + "src/Item.tsx": ""}
		files := NewFileSet(names)
		reads := 0
		view := &overlay{FileSet: files, read: func(name string) (string, bool) {
			reads++
			return "from current version", true
		}}
		for _, name := range []string{"src", "src/", "src/item.ts", "src/item.d.ts", "src/Item.tsx", "src/item.tsx", "src/missing"} {
			p := root + name
			_, ok := names[p]
			if view.FileExists(p) != ok || view.DirectoryExists(p) != (name == "src" || name == "src/") {
				t.Fatalf("bad path lookup for %s", p)
			}
		}
		if reads != 0 {
			t.Fatal("existence probes read source files")
		}
		for _, name := range []string{root + "missing", root + "src/../src/item.ts", root + "src/item.d.ts", root + "src"} {
			if _, ok := view.ReadFile(name); ok {
				t.Errorf("unexpected read %q", name)
			}
		}
		if text, ok := view.ReadFile(root + "src/item.ts"); !ok || text != "from current version" || reads != 1 {
			t.Fatal("did not read exactly one current version")
		}
		if err := view.WriteFile(root+"other.ts", ""); err == nil || view.FileExists(root+"other.ts") {
			t.Fatal("overlay accepted a write")
		}
	}
}

func TestCheckSyntaxAndFileDirectives(t *testing.T) {
	const disabled = "typescriptCheckDisabled"
	const jsType = "/** @type {number} */\nconst value = 'bad';"
	for _, tc := range []struct {
		name, file, text, config, reason string
		codes                            []int32
	}{
		{"both phases", "main.ts", "const count = 012; const value: number = 'bad';", "", "", []int32{1121, 2322}},
		{"invalid Unicode scalar", "main.js", `const text = '\u{110000}';`, "", "", []int32{1198}},
		{"missing dependency", "main.ts", "import {value} from './missing'; const count = 09; value();", "", "typescriptMissingDependency", []int32{1489}},
		{"invalid reference", "main.ts", "/// <reference path=abc />\nconst n = 1;", "", "", []int32{1084}},
		{"no check TS", "main.ts", "// @ts-nocheck\nconst n = 09; const value: number = 'bad';", "", disabled, []int32{1489}},
		{"no check JS", "main.js", "// @ts-nocheck\nconst n = 012;\n" + jsType, "", disabled, []int32{1121}},
		{"unchecked JS syntax", "main.js", "const count: number = 1;", `{"checkJs":false}`, disabled, []int32{8010}},
		{"JS file opt-in", "main.js", "// @ts-check\n" + jsType, `{"checkJs":false}`, "", []int32{2322}},
		{"config noCheck", "main.ts", "const n = 09; const value: number = 'bad';", `{"noCheck":true}`, disabled, []int32{1489}},
		{"valid octal and suppressed type", "main.ts", "const count = 0o12;\n// @ts-expect-error\nconst value: string = count;", "", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "/project/" + tc.file
			files := map[string]string{name: tc.text}
			var config string
			if tc.config != "" {
				config = "/project/tsconfig.json"
				files[config] = `{"compilerOptions":` + tc.config + `,"files":["` + tc.file + `"]}`
			}
			got, reason := Check(t.Context(), name, config, strings.HasSuffix(name, ".js"), NewFileSet(files), func(path string) (string, bool) {
				text, ok := files[path]
				return text, ok
			})
			var codes []int32
			for _, d := range got {
				codes = append(codes, d.Code)
			}
			if reason != tc.reason || !slices.Equal(codes, tc.codes) {
				t.Fatalf("got %v (%q), want %v (%q)", got, reason, tc.codes, tc.reason)
			}
		})
	}
}

func TestCheckSyntaxLimit(t *testing.T) {
	const name = "/project/main.ts"
	text := strings.Repeat("09;\n", 105)
	got, reason := Check(t.Context(), name, "", false, NewFileSet(map[string]string{name: ""}), func(path string) (string, bool) {
		return text, path == name
	})
	if len(got) != 100 || reason != "typescriptDiagnosticLimit" || got[99].Start != 99*4 {
		t.Fatalf("syntax limit: got %d diagnostics (%q)", len(got), reason)
	}
}

func TestCheckPreCancelled(t *testing.T) {
	const name = "/project/main.ts"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, reason := Check(ctx, name, "", false, NewFileSet(map[string]string{name: ""}), func(path string) (string, bool) {
		t.Fatalf("read %q after cancellation", path)
		return "", false
	})
	if len(got) != 0 || reason != "typescriptUnavailable" {
		t.Fatalf("cancelled check: %v (%q)", got, reason)
	}
}

func TestConfiguredDeclarations(t *testing.T) {
	const main = "/p/src/main.ts"
	const config = "/p/tsconfig.json"
	const ambient = "/p/types/env.d.ts"
	const ignored = "/p/types/ignored.d.ts"
	for _, tc := range []struct {
		name, spec string
		applies    bool
	}{
		{"include with exclusion", `"include":["src","types"], "exclude":["types/ignored.d.ts"]`, true},
		{"explicit declarations", `"files":["src/main.ts", "types/env.d.ts"]`, true},
		{"not selected", `"include":["src"]`, false},
		{"active outside project", `"files":["types/env.d.ts"]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			texts := map[string]string{
				main:                  "const value: string = token;",
				config:                `{"compilerOptions":{"strict":true},` + tc.spec + `}`,
				ambient:               "declare const token: number;",
				ignored:               "declare const token: string;",
				"/p/src/unrelated.ts": "const token = '';",
			}
			var readAmbient bool
			for _, completion := range []bool{false, true} {
				roots := []string{main}
				opts, _ := programOptions(roots, config, false, NewFileSet(texts), func(name string) (string, bool) {
					if name != config {
						t.Fatalf("unexpected source read while parsing config: %q", name)
					}
					return texts[name], true
				}, completion)
				want := roots
				if tc.applies {
					want = []string{main, ambient}
				}
				if !slices.Equal(opts.Config.FileNames(), want) {
					t.Fatalf("completion %v: roots %v, want %v", completion, opts.Config.FileNames(), want)
				}
			}
			items, _ := Check(t.Context(), main, config, false, NewFileSet(texts), func(name string) (string, bool) {
				switch name {
				case ambient:
					readAmbient = true
				case main, config:
				default:
					t.Fatalf("read unrelated declaration or source: %q", name)
				}
				return texts[name], true
			})
			wantCode := int32(2304)
			if tc.applies {
				wantCode = 2322
			}
			if readAmbient != tc.applies || len(items) != 1 || items[0].Code != wantCode {
				t.Fatalf("ambient read %v, diagnostics %v, want TS%d", readAmbient, items, wantCode)
			}
		})
	}
}

func TestLargeDeclarationSetKeepsImportGraph(t *testing.T) {
	const main = "/p/main.ts"
	const config = "/p/tsconfig.json"
	const referenced = "/p/env.d.ts"
	texts := map[string]string{
		main:       "/// <reference path=\"./env.d.ts\" />\nconst n: string = flag;",
		config:     `{"compilerOptions":{"strict":true}}`,
		referenced: "declare const flag: number;",
	}
	for i := 0; i < maxAmbientFiles; i++ {
		texts[fmt.Sprintf("/p/extra-%d.d.ts", i)] = "declare const extra: string;"
	}
	got, _ := Check(t.Context(), main, config, false, NewFileSet(texts), func(name string) (string, bool) {
		if name != main && name != config && name != referenced {
			t.Fatalf("large graph read unrelated declaration: %q", name)
		}
		return texts[name], true
	})
	if len(got) != 1 || got[0].Code != 2322 {
		t.Fatalf("explicitly referenced declaration lost: %v", got)
	}
}

func TestLargeSDKHonorsOnlyExplicitAmbientFilesInActiveProject(t *testing.T) {
	const main, config, sdk = "/p/main.ts", "/p/tsconfig.json", "/p/types/api.d.ts"
	const src = `import type { Document } from "api";
declare const doc: Document;
doc.lineAt(2)`
	const api = `declare module "api" { export interface Document { lineAt(n: number): string; } }`
	for _, tc := range []struct {
		config string
		want   bool
	}{
		{`{"include":["./*.ts","./types/api.d.ts"]}`, true},
		{`{"files":["./main.ts","./types/api.d.ts"]}`, true},
		{`{"include":["*.ts","types/api.d.ts"],"exclude":["types/**"]}`, false},
		{`{"include":["types/api.d.ts"]}`, false},
		{`{"include":["*.ts","types/*.d.ts"]}`, false},
	} {
		t.Run(tc.config, func(t *testing.T) {
			data := map[string]string{main: src, config: tc.config, sdk: api}
			for i := 0; i < maxAmbientFiles; i++ {
				data[fmt.Sprintf("/p/types/unrelated-%d.d.ts", i)] = "declare const ignored: number;"
			}
			files := NewFileSet(data)
			check := func(want bool) {
				t.Helper()
				q := MemberQuery{Method: "textDocument/definition", At: Position{Line: 2, Character: 4}, Offset: strings.Index(src, "lineAt")}
				r, ok := Members(t.Context(), []string{main}, config, files, func(name string) (string, bool) {
					if name != main && name != sdk && name != config {
						t.Errorf("unrelated declaration read: %s", name)
					}
					body, found := data[name]
					return body, found
				}, q)
				if ok != want || want && (len(r.Sites) != 1 || r.Sites[0].Path != sdk || r.Sites[0].Range.Start.Character != uint32(strings.Index(api, "lineAt"))) {
					t.Errorf("ok %t, sites %v, want declaration %t", ok, r.Sites, want)
				}
			}
			check(tc.want)
			data[sdk] = ""
			check(false)
			data[sdk] = api
			check(tc.want)
		})
	}
}
