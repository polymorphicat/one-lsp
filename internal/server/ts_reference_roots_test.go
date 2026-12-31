package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestScriptLargeGraphActiveReference(t *testing.T) {
	for _, lang := range []struct {
		name, ext, body string
	}{
		{"typescript", ".ts", "export class Store { $保留<T>(item: T) { return item } }"},
		{"javascript", ".js", "export class Store { $保留(item) { return item } }"},
	} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"lib", "app", "other", "noise"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := tsGraphWriter(t, root)
			for i := 0; i < tsFileLimit+3; i++ {
				write(fmt.Sprintf("noise/file%03d%s", i, lang.ext), "export {}")
			}
			model := write("lib/model"+lang.ext, lang.body)
			caller := write("app/use"+lang.ext, "export {}")
			other := write("other/decoy"+lang.ext, "export {}")
			const use = "import { Store as Box } from '../lib/model';\nconst label = `🌳 ${new Box().$保留(42)}`;"
			const decoy = "class Box { $保留() {} }\nnew Box().$保留();"
			s := tsSession(t, root, lang.name)
			doc := document{URI: model, Version: 1, Text: lang.body}
			target := params{Document: doc, Position: syntax.Positions([]byte(lang.body))(strings.Index(lang.body, "$保留") + 1)}
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: other, Version: 1, Text: decoy}})
			s.changeDocument("textDocument/didOpen", params{Document: document{URI: caller, Version: 1, Text: use}})
			refs := func(want string) {
				t.Helper()
				reply, failure := s.query(request{Method: "textDocument/references"}, target)
				if failure != nil {
					t.Fatal(failure)
				}
				got := reply.([]protocol.Location)
				if want == "" {
					if len(got) != 0 {
						t.Fatal("stale or unrelated reference", got)
					}
					return
				}
				pos := syntax.Positions([]byte(want))(strings.LastIndex(want, "$保留"))
				if len(got) != 1 || got[0].URI != caller || got[0].Range.Start != pos {
					t.Fatalf("expected only current overlay %s:%+v, got %v", caller, pos, got)
				}
			}
			edit := func(version int, body string) {
				s.changeDocument("textDocument/didChange", params{Document: document{URI: caller, Version: version}, Changes: []struct {
					Text string `json:"text"`
				}{{body}}})
			}
			refs(use)
			edit(2, decoy)
			refs("")
			edit(3, "\n"+use)
			refs("\n" + use)
			edit(2, decoy) // Late notification, not the current buffer.
			refs("\n" + use)
			if lang.name == "typescript" {
				target.NewName = "record"
				if reply, failure := s.query(request{Method: "textDocument/rename"}, target); failure == nil || reply != nil {
					t.Fatal("incomplete graph authorized edits", reply, failure)
				}
			}
			s.changeDocument("textDocument/didClose", params{Document: document{URI: caller}})
			refs("")
		})
	}
}

func TestScriptSnapshotActiveReference(t *testing.T) {
	const model = "export class Store { keep(item) { return item } }"
	const use = "import {Store} from '../model';\nnew Store().keep(1)"
	for _, ext := range []string{".ts", ".js"} {
		t.Run(ext, func(t *testing.T) {
			input := map[string]string{"model" + ext: model}
			for i := range tsFileLimit {
				input[fmt.Sprintf("noise/file%03d%s", i, ext)] = "export {}"
			}
			s, _ := createSnapshot(t, input)
			target := snapshotQuery(s.uri("model"+ext), 0, strings.Index(model, "keep"))
			caller := s.uri("app/use" + ext)
			snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": caller, "version": 1, "text": use}}, 0)
			got := snapshotRequest(t, s, "textDocument/references", target, 0).([]protocol.Location)
			if len(got) != 1 || got[0].URI != caller {
				t.Fatal(got)
			}
			snapshotRequest(t, s, "textDocument/didClose", obj{"textDocument": obj{"uri": caller}}, 0)
			if got := snapshotRequest(t, s, "textDocument/references", target, 0).([]protocol.Location); len(got) != 0 {
				t.Fatal("closed snapshot overlay retained", got)
			}
		})
	}
}

func TestScriptReferenceCancellation(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	for i := range tsFileLimit {
		write(fmt.Sprintf("file%03d.ts", i), "export {}")
	}
	const body = "export interface Box { keep(): void }"
	path := filePath(write("box.ts", body))
	s := tsSession(t, root)
	v := s.typeView()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	v.ctx = ctx
	v.openSources = func(yield func(string, string) bool) {
		cancel()
		yield(filepath.Join(root, "file000.ts"), "value.keep()")
	}
	in, _ := v.tsInput(path, false, body)
	roots := v.tsReverseRoots(in, filepath.ToSlash(path), body, strings.Index(body, "keep"), false)
	if roots != nil || len(in.loaded) != 1 {
		t.Fatal("selected callers after cancellation", roots, len(in.loaded))
	}
}

// The same alias can name different libraries in two configured projects.
// Loading the second source with the first project's paths would fabricate a use.
func TestScriptReferenceConfigBoundary(t *testing.T) {
	const model = "export class Store { keep<T>(item: T) { return item } }"
	const use = "import { Store } from '@model';\nnew Store().keep(1)"
	for _, size := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			files := map[string]string{
				"lib/model.ts":        model,
				"other/model.ts":      model,
				"tsconfig.json":       `{"compilerOptions":{"paths":{"@model":["./lib/model"]}}}`,
				"other/tsconfig.json": `{"compilerOptions":{"paths":{"@model":["./model"]}}}`,
			}
			for i := range size {
				files[fmt.Sprintf("noise/file%d.ts", i)] = "export {}"
			}
			s, _ := createSnapshot(t, files)
			for _, file := range []string{"app/use.ts", "other/use.ts"} {
				snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": s.uri(file), "version": 1, "text": use}}, 0)
			}
			for _, pair := range [][2]string{{"lib/model.ts", "app/use.ts"}, {"other/model.ts", "other/use.ts"}} {
				query := snapshotQuery(s.uri(pair[0]), 0, strings.Index(model, "keep"))
				got := snapshotRequest(t, s, "textDocument/references", query, 0).([]protocol.Location)
				if len(got) != 1 || got[0].URI != s.uri(pair[1]) {
					t.Fatalf("references from %s: %v", pair[0], got)
				}
			}
		})
	}
}

func TestScriptReferenceBudget(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "model.ts")
	const body = "export class Store { keep<T>(item: T) { return item } }"
	m := newManifest(onDemand)
	m.discover(name)
	var paths []string
	for i := 0; i < tsFileLimit+20; i++ {
		path := filepath.Join(root, "client", fmt.Sprintf("file%03d.ts", i))
		m.discover(path)
		paths = append(paths, path)
	}
	v := typeView{ctx: t.Context(), roots: []string{root}, manifest: m, hasConfig: func(string) bool { return false }}
	for _, size := range []int{20, 128 << 10} {
		value := "s.keep(3);" + strings.Repeat(" ", size)
		v.read = func(string) []byte { return []byte(value) }
		v.openSources = func(yield func(string, string) bool) {
			// The ordering of live sessions and snapshot maps is unspecified.
			for i := len(paths) - 1; i >= 0; i-- {
				if !yield(paths[i], value) {
					return
				}
			}
		}
		in, _ := v.tsInput(name, false, body)
		roots := v.tsReverseRoots(in, filepath.ToSlash(name), body, strings.Index(body, "keep"), false)
		if len(roots) < 2 || roots[0] != filepath.ToSlash(name) || roots[1] != filepath.ToSlash(paths[0]) {
			t.Fatalf("unexpected root ordering: %v", roots)
		}
		bytes := 0
		for _, s := range in.loaded {
			bytes += len(s)
		}
		if len(roots) != len(in.loaded) || len(in.loaded) > 7*tsFileLimit/8 || bytes > tsInputLimit {
			t.Fatalf("roots=%d, files=%d, bytes=%d", len(roots), len(in.loaded), bytes)
		}
	}
}

func TestScriptReferenceReservesCallerReceiver(t *testing.T) {
	const base = "import { busy } from './busy'; export class Base { keep() { busy() } }"
	const child = "import { Base } from './base'; export class Child extends Base {}"
	const use = "import { Child } from '../lib/child'; new Child().keep()"
	for _, ext := range []string{".ts", ".js"} {
		t.Run(ext, func(t *testing.T) {
			files := map[string]string{"lib/base" + ext: base, "lib/child" + ext: child}
			var busy strings.Builder
			for i := range tsFileLimit + 1 {
				fmt.Fprintf(&busy, "import { value%d } from '../noise/file%d';\n", i, i)
				files[fmt.Sprintf("noise/file%d%s", i, ext)] = fmt.Sprintf("export const value%d = 0;", i)
			}
			files["lib/busy"+ext] = busy.String() + "export function busy() {}"
			s, _ := createSnapshot(t, files)
			snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": s.uri("lib/base" + ext), "version": 1, "text": base}}, 0)
			for i := range tsFileLimit/8 + 1 {
				uri := s.uri(fmt.Sprintf("addon/decoy%d%s", i, ext))
				snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": uri, "version": 1, "text": "export class Other { keep() {} } new Other().keep()"}}, 0)
			}
			target := snapshotQuery(s.uri("lib/base"+ext), 0, strings.Index(base, "keep"))
			caller := s.uri("app/call" + ext)
			snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": caller, "version": 1, "text": use}}, 0)
			got := snapshotRequest(t, s, "textDocument/references", target, 0).([]protocol.Location)
			if len(got) != 1 || got[0].URI != caller || int(got[0].Range.Start.Character) != strings.Index(use, "keep") {
				t.Fatalf("expected inherited member call across a busy declaration dependency, got %v", got)
			}
		})
	}
}
