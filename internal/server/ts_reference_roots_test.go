package server

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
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

func TestScriptClosedCallersAcrossDirectories(t *testing.T) {
	for _, lang := range []struct{ name, ext string }{{"typescript", ".ts"}, {"javascript", ".js"}} {
		t.Run(lang.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"lib", "desktop", "web", "noise", "separate"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := tsGraphWriter(t, root)
			for i := range tsFileLimit {
				write(fmt.Sprintf("noise/f%d%s", i, lang.ext), "export const n=0")
			}
			const model = "export class Store { saveEntry(value) { return value } $保留() {} }"
			const use = "import {Store as Local} from '../lib/public.js';\n/*🌱*/ new Local().saveEntry(1); new Local().$保留()"
			target := write("lib/model"+lang.ext, model)
			write("lib/public"+lang.ext, "export * from './model.js'")
			write("lib/other"+lang.ext, model)
			write("tsconfig.json", "{}")
			write("separate/tsconfig.json", "{}")
			write("separate/client"+lang.ext, use)
			write("noise/wrong"+lang.ext, strings.Replace(use, "public", "other", 1))
			write("noise/comment"+lang.ext, "// new Store().saveEntry(1)")
			first := write("desktop/first"+lang.ext, use)
			second := write("web/second"+lang.ext, "export {}")
			s := tsSession(t, root, lang.name)
			s.ctx = t.Context()
			p := params{Document: document{URI: target}, Position: protocol.Position{Character: uint32(strings.Index(model, "saveEntry"))}}
			where := syntax.Positions([]byte(use))(strings.Index(use, "saveEntry"))
			check := func(want ...string) {
				t.Helper()
				answer, err := s.query(request{Method: "textDocument/references"}, p)
				if err != nil {
					t.Fatal(err)
				}
				got := answer.([]protocol.Location)
				expected := map[string]bool{}
				for _, uri := range want {
					expected[uri] = true
				}
				for _, hit := range got {
					if !expected[hit.URI] || hit.Range.Start != where {
						t.Fatalf("unexpected reference %v, expected %v", hit, want)
					}
					delete(expected, hit.URI)
				}
				if len(expected) > 0 {
					t.Fatalf("missing closed callers %v, got %v", expected, got)
				}
			}
			check(first)
			// The previous scan populated ASCII hints. Unicode names must
			// still reach the versioned reader for the very same files.
			p.Position = syntax.Positions([]byte(model))(strings.Index(model, "$保留"))
			where = syntax.Positions([]byte(use))(strings.Index(use, "$保留"))
			check(first)
			p.Position = syntax.Positions([]byte(model))(strings.Index(model, "saveEntry"))
			where = syntax.Positions([]byte(use))(strings.Index(use, "saveEntry"))
			write("web/second"+lang.ext, use)
			s.watchedFile(second, false)
			check(first, second)
			p.Document.URI, p.Position = first, where
			check(first, second)
			edit := document{URI: second, Version: 1, Text: strings.Replace(use, "saveEntry", "missing", 1)}
			s.changeDocument("textDocument/didOpen", params{Document: edit})
			check(first)
			s.changeDocument("textDocument/didClose", params{Document: edit})
			check(first, second)
			if err := os.Remove(filePath(second)); err != nil {
				t.Fatal(err)
			}
			s.watchedFile(second, true)
			check(first)
			edit = document{URI: target, Version: 1, Text: "export class Store {}"}
			s.changeDocument("textDocument/didOpen", params{Document: edit})
			check()
		})
	}
}

func TestScriptDollarWordBoundaries(t *testing.T) {
	for _, tc := range []struct {
		src, name string
		match     bool
	}{
		{"obj.$dispose()", "dispose", false},
		{"obj.dispose$()", "dispose", false},
		{"obj.a$dispose$b()", "dispose", false},
		{"obj.$dispose()", "$dispose", true},
		{"api.obj$dispose()", "$dispose", false},
		{"obj.dispose$()", "dispose$", true},
		{"obj.$dispose(); obj.dispose()", "dispose", true},
		{"const s = `item ${dispose()}`", "dispose", true},
		{"obj.$()", "$", true},
		{"obj.$保留()", "$保留", true},
	} {
		if containsScriptName(tc.src, tc.name, strings.Index) != tc.match ||
			containsScriptName([]byte(tc.src), []byte(tc.name), bytes.Index) != tc.match {
			t.Errorf("script token %q in %q: want %v", tc.name, tc.src, tc.match)
		}
	}
	if !containsIdentifier([]byte("$dispose"), []byte("dispose")) {
		t.Fatal("non-script token filter changed")
	}
}

func TestScriptReferenceRootsIgnoreFalsePositiveWordHints(t *testing.T) {
	for _, ext := range []string{".js", ".ts"} {
		root := t.TempDir()
		model := filepath.Join(root, "store"+ext)
		noise := filepath.Join(root, "other"+ext)
		caller := filepath.Join(root, "use"+ext)
		m := newManifest(onDemand)
		src := map[string]string{
			model:  "export class Store { dispose(){} }",
			noise:  "x.$dispose(); x.dispose$()",
			caller: "x.dispose()",
		}
		for name := range src {
			m.discover(name)
		}
		v := typeView{ctx: t.Context(), manifest: m, roots: []string{root},
			hasConfig: func(string) bool { return false },
			read:      func(path string) []byte { return []byte(src[path]) },
			openSources: func(yield func(string, string) bool) {
				if yield(noise, src[noise]) {
					yield(caller, src[caller])
				}
			},
		}
		name := filepath.ToSlash(model)
		in, _ := v.tsInput(model, ext == ".js", src[model])
		for _, state := range []string{"cold", "miss", "collision"} {
			if state != "cold" {
				h := &tsWordHint{}
				if state == "collision" {
					for i := range h.bits {
						h.bits[i] = ^uint64(0)
					}
				}
				m.tsWords[noise] = h
			}
			got := v.tsCallerCandidates(in, name, "dispose", false)
			if len(got) != 1 || got[0].name != filepath.ToSlash(caller) {
				t.Fatalf("%s %s: batch roots %v", ext, state, got)
			}
		}
		if got := v.openTSCallers(in, name, "dispose"); len(got) != 1 || got[0] != filepath.ToSlash(caller) {
			t.Fatalf("open callers %v", got)
		}
		v.openSources = nil
		got := v.nearbyTSRoots(in, name, src[model], strings.Index(src[model], "dispose"))
		if len(got) != 2 || got[1] != filepath.ToSlash(caller) {
			t.Fatalf("adjacent roots %v", got)
		}
	}
}

func TestScriptClosedReferenceHints(t *testing.T) {
	root := t.TempDir()
	model := filepath.Join(root, "model.ts")
	caller := filepath.Join(root, "client", "use.ts")
	m := newManifest(onDemand)
	m.discover(model)
	m.discover(caller)
	for i := range tsFileLimit {
		m.discover(filepath.Join(root, "noise", fmt.Sprintf("unused%d.ts", i)))
	}
	reads := 0
	v := typeView{ctx: t.Context(), roots: []string{root}, manifest: m, hasConfig: func(string) bool { return false }}
	v.read = func(path string) []byte {
		reads++
		if path == caller {
			return []byte("user.keep(42); user.$next()")
		}
		return []byte{}
	}
	in, _ := v.tsInput(model, false, "export class User { keep() {} $next() {} }")
	for i, word := range []string{"keep", "$next"} {
		reads = 0
		paths := v.tsCallerCandidates(in, filepath.ToSlash(model), word, false)
		if len(paths) != 1 || paths[0].name != filepath.ToSlash(caller) || i == 1 && reads != 1 {
			t.Fatalf("%s: paths=%v reads=%d", word, paths, reads)
		}
	}
	m.discover(caller)
	if m.tsWords[caller] != nil {
		t.Fatal("stale member hint after a watcher event")
	}
}

func TestScriptClosedReferenceBatches(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"lib", "app"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := tsGraphWriter(t, root)
	const model = "export class Store { save(value:number) { return value } }"
	const caller = "import {Store} from '../lib/model';\nnew Store().save(1)"
	const decoy = "import {Store} from '../lib/other';\nnew Store().save(1)"
	target := write("lib/model.ts", model)
	write("lib/other.ts", model)
	var users []string
	for i := range tsFileLimit + 26 {
		body := caller
		if i%9 == 1 {
			body = decoy
		}
		uri := write(fmt.Sprintf("app/f%03d.ts", i), body)
		if body == caller {
			users = append(users, uri)
		}
	}
	s := tsSession(t, root)
	s.ctx = t.Context()
	doc := document{URI: target, Text: model, Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	p := params{Document: doc, Position: protocol.Position{Character: uint32(strings.Index(model, "save"))}}
	check := func(want []string, include bool) {
		t.Helper()
		p.Context.IncludeDeclaration = include
		got, err := s.query(request{Method: "textDocument/references"}, p)
		if err != nil {
			t.Fatal(err)
		}
		locs := got.([]protocol.Location)
		if include {
			if len(locs) == 0 || locs[len(locs)-1].URI != target || locs[len(locs)-1].Range.Start != p.Position {
				t.Fatalf("missing declaration in %d sites", len(locs))
			}
			locs = locs[:len(locs)-1]
		}
		if len(locs) != len(want) {
			t.Fatalf("got %d references, want %d", len(locs), len(want))
		}
		for i, loc := range locs {
			if loc.URI != want[i] || loc.Range.Start.Line != 1 || loc.Range.Start.Character != 12 {
				t.Fatalf("site %d = %v, want %s", i, loc, want[i])
			}
		}
	}
	check(users, false)
	first := s.manifest.tsReferences
	if first == nil || len(first.inputs) <= tsFileLimit || first.size > tsReferenceCacheBudget {
		t.Fatal("expected a bounded reusable result for all batches")
	}
	if first.active != filepath.ToSlash(filePath(target)) || first.at != tsbridge.Position(p.Position) {
		t.Fatal("cached primary graph does not identify its source and cursor")
	}
	// A second, lexical lookup can materialize a previously scanned
	// caller without changing the bytes seen by the TypeScript checker.
	if p := filePath(users[0]); s.manifest.files[p] != "" || s.manifest.tsWords[p] == nil {
		t.Fatal("expected unparsed caller with a word hint")
	}
	if got := s.reload(users[0]); string(got) != caller {
		t.Fatal("failed to materialize the caller")
	}
	check(users, false)
	if s.manifest.tsReferences != first {
		t.Fatal("did not reuse checked batches")
	}
	check(users, true)
	if s.manifest.tsReferences == first {
		t.Fatal("includeDeclaration reused an incompatible result")
	}
	last := users[len(users)-1]
	if err := os.WriteFile(filePath(last), []byte(decoy), 0600); err != nil {
		t.Fatal(err)
	}
	// A closed, pending caller can change before the watcher arrives.
	check(users[:len(users)-1], true)
	s.watchedFile(last, false)
	if s.manifest.tsReferences != nil {
		t.Fatal("retained reference cache after a watcher event")
	}
	check(users[:len(users)-1], false)
	p.NewName = "persist"
	if edits, err := s.query(request{Method: "textDocument/rename"}, p); err == nil || edits != nil {
		t.Fatal("partial programs authorized a rename")
	}
}

func TestScriptClosedReferenceCacheSelection(t *testing.T) {
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	for i := range tsFileLimit {
		write(fmt.Sprintf("noise%d.ts", i), "export {}")
	}
	const model = "export class Store { save() {} }"
	a, b := write("a.ts", model), write("b.ts", model)
	const caller = `import {Store as A} from './a';
import {Store as B} from './b';
new A().save();
new B().save();`
	user := write("client.ts", caller)
	s := tsSession(t, root)
	s.ctx = t.Context()
	doc := document{URI: user, Text: caller, Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	check := func(line uint32, decl string) {
		t.Helper()
		q := params{Document: doc, Position: protocol.Position{Line: line, Character: 8}}
		q.Context.IncludeDeclaration = true
		out, err := s.query(request{Method: "textDocument/references"}, q)
		if err != nil {
			t.Fatal(err)
		}
		got := out.([]protocol.Location)
		if len(got) != 2 || got[0].URI != decl || got[1].URI != user || got[1].Range.Start != q.Position {
			t.Fatalf("selection on line %d returned %v", line, got)
		}
	}
	check(2, a)
	first := s.manifest.tsReferences
	check(2, a)
	check(3, b)
	second := s.manifest.tsReferences
	if first == nil || second == nil || first == second || second.older != first {
		t.Fatal("expected independent cursors for declarations sharing a method name")
	}
	check(2, a)
	if s.manifest.tsReferences != first || first.older != second || second.older != nil {
		t.Fatal("did not promote the revalidated caller")
	}
	doc.Version++
	doc.Text = strings.NewReplacer("new A", "new B", "new B", "new A").Replace(caller)
	s.changeDocument("textDocument/didChange", params{Document: doc, Changes: []struct {
		Text string `json:"text"`
	}{{doc.Text}}})
	check(3, a)
	check(2, b)
	for entry := s.manifest.tsReferences; entry != nil; entry = entry.older {
		if entry == first || entry == second {
			t.Fatal("an edit must discard every reference snapshot")
		}
	}
}

func TestScriptReferenceHistoryBudget(t *testing.T) {
	var m manifest
	insert := func(number, size int) {
		path := fmt.Sprintf("file%d.ts", number)
		entry := newTSReferenceCache(tsbridge.Site{Path: path}, "", path, tsbridge.MemberQuery{})
		entry.size = size
		m.storeTSReferences(entry)
	}
	check := func(want int) {
		t.Helper()
		count, cost := 0, 0
		seen := map[tsbridge.Site]bool{}
		for entry := m.tsReferences; entry != nil; entry = entry.older {
			if seen[entry.target] {
				t.Fatal("duplicate entry or cycle")
			}
			seen[entry.target] = true
			count++
			cost += entry.size
		}
		if count != want || cost > tsReferenceCacheBudget {
			t.Fatalf("%d entries (%d bytes), want %d within budget", count, cost, want)
		}
	}
	for i := range tsQueryHistory * 3 {
		insert(i, 100)
	}
	check(tsQueryHistory)
	insert(100, tsReferenceCacheBudget-100)
	check(2)
	insert(100, tsReferenceCacheBudget)
	check(1)
	insert(101, tsReferenceCacheBudget+1)
	check(1)
	if m.tsReferences.target.Path != "file100.ts" {
		t.Fatal("oversized query displaced cached results")
	}
}

func TestScriptClosedReferenceBatchCancellation(t *testing.T) {
	root := t.TempDir()
	const body = "export class Store { keep() {} }"
	write := tsGraphWriter(t, root)
	target := write("model.ts", body)
	if err := os.MkdirAll(filepath.Join(root, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range tsFileLimit + 1 {
		write(fmt.Sprintf("app/use%d.ts", i), "import {Store} from '../model';new Store().keep()")
	}
	for _, mode := range []string{"serial", "live"} {
		t.Run(mode, func(t *testing.T) {
			s := tsSession(t, root)
			v := s.typeView()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v.ctx = ctx
			// Count the initial graph and the subsequent caller scan,
			// including reads using a private worker buffer.
			var reads atomic.Int32
			record := func(p string) {
				if filepath.Base(filepath.Dir(p)) == "app" && reads.Add(1) == tsFileLimit+9 {
					cancel()
				}
			}
			read := v.read
			v.read = func(p string) []byte {
				record(p)
				return read(p)
			}
			if mode == "serial" {
				v.projectReader = nil
			} else {
				factory := v.projectReader
				v.projectReader = func() tsProjectReader {
					worker := factory()
					return func(input *tsProjectInput, verify bool) []byte {
						record(input.path)
						return worker(input, verify)
					}
				}
			}
			_, ok := v.tsMember(target, tsbridge.MemberQuery{Method: "textDocument/references", At: tsbridge.Position{Character: uint32(strings.Index(body, "keep"))}})
			if ctx.Err() == nil {
				t.Fatalf("cancellation point was not reached after %d reads", reads.Load())
			}
			if ok || s.manifest.tsReferences != nil {
				t.Fatalf("published a partial result after %d caller reads", reads.Load())
			}
		})
	}
}

func TestScriptClosedNestedInheritance(t *testing.T) {
	const base = "import './busy'; export class Store { keep() {} }"
	const middle = "import {Store} from '../lib/base'; export class Middle extends Store {}"
	const caller = `import {Middle as Parent} from '../types/child';
function test() { const child = new class extends Parent { work() { this.keep() } }; child.keep(); }`
	input := map[string]string{
		"lib/base.ts":    base,
		"types/child.ts": middle,
		"app/use.ts":     caller,
	}
	var busy strings.Builder
	for i := range tsFileLimit + 1 {
		fmt.Fprintf(&busy, "import '../noise/f%d';\n", i)
		input[fmt.Sprintf("noise/f%d.ts", i)] = "export {}"
	}
	input["lib/busy.ts"] = busy.String()
	s, _ := createSnapshot(t, input)
	target := snapshotQuery(s.uri("lib/base.ts"), 0, strings.Index(base, "keep"))
	got := snapshotRequest(t, s, "textDocument/references", target, 0).([]protocol.Location)
	if len(got) != 2 || got[0].URI != s.uri("app/use.ts") || got[1].URI != s.uri("app/use.ts") || got[0].Range.Start.Character >= got[1].Range.Start.Character {
		t.Fatalf("missing or spurious inherited references: %v", got)
	}
}

func TestScriptClosedReferenceByteLimit(t *testing.T) {
	const base = "export class Store { keep() {} }"
	const use = "import {Store} from './base'; new Store().keep();"
	root := t.TempDir()
	write := tsGraphWriter(t, root)
	target := write("base.ts", base)
	for i := range 5 {
		write(fmt.Sprintf("use%d.ts", i), use)
	}
	s := tsSession(t, root)
	v := s.typeView()
	v.ctx = t.Context()
	read := v.read
	big := []byte(use + "/*" + strings.Repeat(" ", tsInputLimit/4-len(use)-4) + "*/")
	v.read = func(p string) []byte {
		if strings.HasPrefix(filepath.Base(p), "use") {
			return big
		}
		return read(p)
	}
	result, ok := v.tsMember(target, tsbridge.MemberQuery{Method: "textDocument/references", At: tsbridge.Position{Character: uint32(strings.Index(base, "keep"))}})
	if !ok || len(result.Sites) != 5 {
		t.Fatalf("expected five checked callers across byte-bounded programs, got %v", result.Sites)
	}
}

func TestScriptClosedReceiverImports(t *testing.T) {
	const base = "import './busy'; export class Store { keep() {} }"
	const provider = "import {Store} from '../lib/base'; export class Client extends Store {} export function make() { return new Client() }"
	const caller = `import {make as create, Client as User} from '../types/client';
const client = create(); client.keep();
function run(value: User) { value.keep() }
function other(client: {keep(): void}) { client.keep() }
import {Host} from '../types/host';
class Screen extends Host { show() { this.team.keep() } }
import {Wrapped} from '../types/wrapped';
function wrap<T>(x: T): T { return x }
const resource = wrap(new Wrapped()); resource.keep();`
	input := map[string]string{"lib/base.ts": base, "types/client.ts": provider}
	input["types/host.ts"] = "import {Store} from '../lib/base'; export class Host { protected team = new Store() }"
	input["types/wrapped.ts"] = "import {Store} from '../lib/base'; export class Wrapped extends Store {}"
	var busy strings.Builder
	for i := range tsFileLimit + 1 {
		fmt.Fprintf(&busy, "import '../noise/f%d';\n", i)
		input[fmt.Sprintf("noise/f%d.ts", i)] = "export {}"
	}
	input["lib/busy.ts"] = busy.String()
	input["app/use.ts"] = busy.String() + caller
	s, _ := createSnapshot(t, input)
	target := snapshotQuery(s.uri("lib/base.ts"), 0, strings.Index(base, "keep"))
	got := snapshotRequest(t, s, "textDocument/references", target, 0).([]protocol.Location)
	if len(got) != 4 {
		t.Fatalf("expected an imported factory, annotated receiver, inherited field and wrapped value: %v", got)
	}
	for i, line := range []uint32{tsFileLimit + 2, tsFileLimit + 3, tsFileLimit + 6, tsFileLimit + 9} {
		if got[i].URI != s.uri("app/use.ts") || got[i].Range.Start.Line != line {
			t.Fatalf("unexpected receiver: %v", got)
		}
	}
}

func TestTypeScriptNamespaceFunctionReferences(t *testing.T) {
	const library = `export namespace Layout {
  export function build() { return 1 }
  export function delegated() { return build() }
}`
	const caller = `import { Layout as Style } from '../lib/layout';
Style.build();
function unrelated(Style: {build(): void}) { Style.build() }`
	for _, count := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"lib", "app", "test", "noise"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := tsGraphWriter(t, root)
			for i := range count {
				write(fmt.Sprintf("noise/file%d.ts", i), "export {}")
			}
			target := write("lib/layout.ts", library)
			write("lib/other.ts", library)
			write("noise/other.ts", strings.Replace(caller, "layout", "other", 1))
			app := write("app/main.ts", caller)
			test := write("test/main.ts", caller)
			s := tsSession(t, root)
			s.ctx = t.Context()
			call := params{Document: document{URI: app}, Position: protocol.Position{Line: 1, Character: 6}}
			decl := params{Document: document{URI: target}, Position: syntax.Positions([]byte(library))(strings.Index(library, "build"))}
			local := params{Document: document{URI: target}, Position: syntax.Positions([]byte(library))(strings.LastIndex(library, "build"))}
			check := func(query params, want bool) {
				t.Helper()
				answer, e := s.query(request{Method: "textDocument/references"}, query)
				if e != nil {
					t.Fatal(e)
				}
				got := answer.([]protocol.Location)
				if !want && len(got) == 0 {
					return
				}
				expected := map[string]protocol.Position{app: call.Position, test: call.Position, target: local.Position}
				if !want || len(got) != len(expected) {
					t.Fatalf("wanted references=%t for %s, got %v", want, query.Document.URI, got)
				}
				for _, loc := range got {
					if at, ok := expected[loc.URI]; !ok || at != loc.Range.Start {
						t.Fatalf("wrong namespace reference %v", loc)
					}
					delete(expected, loc.URI)
				}
			}
			check(call, true)
			check(decl, true)
			check(local, true)
			for _, p := range []params{call, decl, local} {
				p.NewName = "assemble"
				if reply, failure := s.query(request{Method: "textDocument/rename"}, p); failure == nil || reply != nil {
					t.Fatal("unverified namespace callers authorized edits", reply, failure)
				}
			}
			doc := document{URI: target, Text: "export namespace Layout { function hidden() {} }", Version: 1}
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			check(call, false)
			s.changeDocument("textDocument/didClose", params{Document: doc})
			check(call, true)
		})
	}
}

func TestTypeScriptObjectLiteralReferences(t *testing.T) {
	const model = "export interface Box { save(): void }"
	const objects = `import {Box} from './box';
const a = <Box>{save() {}};
const b = <Box>{save() {}};
const c: Box = {save: () => {}};
const other = {save() {}};`
	const caller = "import {Box} from './box'; function submit(b: Box) { b.save() }"
	for _, count := range []int{0, tsFileLimit} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			for i := range count {
				write(fmt.Sprintf("noise%d.ts", i), "export {}")
			}
			target := write("box.ts", model)
			source := write("impl.ts", objects)
			user := write("use.ts", caller)
			s := tsSession(t, root)
			s.ctx = t.Context()
			for _, line := range []uint32{1, 2, 3} {
				p := params{Document: document{URI: source}, Position: protocol.Position{Line: line, Character: 17}}
				for _, include := range []bool{false, true} {
					p.Context.IncludeDeclaration = include
					answer, e := s.query(request{Method: "textDocument/references"}, p)
					if e != nil {
						t.Fatal(e)
					}
					got := answer.([]protocol.Location)
					want := map[string]map[uint32]bool{target: {0: true}, source: {1: true, 2: true, 3: true}, user: {0: true}}
					if !include {
						delete(want[source], line)
					}
					for _, loc := range got {
						if !want[loc.URI][loc.Range.Start.Line] {
							t.Fatalf("line %d include=%v: unexpected contextual site %v; all %v", line, include, loc, got)
						}
						delete(want[loc.URI], loc.Range.Start.Line)
					}
					for uri, remaining := range want {
						if len(remaining) > 0 {
							t.Fatalf("line %d include=%v: missing %s %v, got %v", line, include, uri, remaining, got)
						}
					}
				}
			}
		})
	}
}

func TestScriptClosedCallbackReceiverImports(t *testing.T) {
	const model = "import './busy'; export interface Store { keep(): void }"
	const context = `import {Store} from '../lib/base';
interface Other { keep(): void }
export declare function onStore(fn: (value: Store) => void): void;
export declare function onOther(fn: (value: Other) => void): void;
export declare const Listener: { register(o: { run(v: Store):void }):void };`
	const source = `import {onStore as listen,onOther,Listener} from '../types/event';
listen(event => event.keep());
Listener.register({ run(s) { const value=s; value.keep() } });
onOther(event => event.keep());
listen((event: {keep():void}) => event.keep());`
	input := map[string]string{"lib/base.ts": model, "types/event.ts": context}
	var busy strings.Builder
	for i := range tsFileLimit + 1 {
		fmt.Fprintf(&busy, "import '../noise/f%d';\n", i)
		input[fmt.Sprintf("noise/f%d.ts", i)] = "export {}"
	}
	input["lib/busy.ts"] = busy.String()
	input["app/use.ts"] = busy.String() + source
	s, _ := createSnapshot(t, input)
	p := snapshotQuery(s.uri("lib/base.ts"), 0, strings.Index(model, "keep"))
	check := func() {
		t.Helper()
		got := snapshotRequest(t, s, "textDocument/references", p, 0).([]protocol.Location)
		if len(got) != 2 {
			t.Fatalf("expected two contextual receivers, got %v", got)
		}
		for i, loc := range got {
			line := tsFileLimit + 2 + i
			col := strings.Index(strings.Split(source, "\n")[i+1], "keep")
			if loc.URI != s.uri("app/use.ts") || loc.Range.Start != (protocol.Position{Line: uint32(line), Character: uint32(col)}) {
				t.Fatalf("wrong contextual receiver: %v", loc)
			}
		}
	}
	check()
	check() // cached graph
	uri := s.uri("types/event.ts")
	changed := strings.ReplaceAll(context, ": Store", ": Other")
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": uri, "version": 1, "text": changed}}, 0)
	if got := snapshotRequest(t, s, "textDocument/references", p, 0).([]protocol.Location); len(got) != 0 {
		t.Fatalf("stale contextual receivers %v", got)
	}
	snapshotRequest(t, s, "textDocument/didClose", obj{"textDocument": obj{"uri": uri}}, 0)
	check()
}

func TestScriptReferenceHintsFirstParse(t *testing.T) {
	const src = "const t = a.run(1)"
	for _, tt := range []struct {
		name  string
		state protocol.ParseState
		text  string
		keep  bool
	}{
		{"unchanged", protocol.Parsed, src, true},
		{"same length edit", protocol.Parsed, "const t = b.run(1)", false},
		{"missing bytes", protocol.Parsed, "", false},
		{"failure", protocol.Failed, src, false},
		{"removed", "", src, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newManifest(onDemand)
			path := "other.js"
			m.discover(path)
			m.rememberTSWords(path, []byte(src))
			m.symbolHints = map[string]*symbolHint{path: {}}
			m.tsReferences = &tsReferenceCache{}
			if tt.text == "" {
				m.mark(path, tt.state)
			} else {
				m.markSource(path, tt.state, []byte(tt.text))
			}
			if (m.tsReferences != nil) != tt.keep || (m.tsWords[path] != nil) != tt.keep || m.symbolHints[path] != nil {
				t.Fatalf("reference cache %v, word filter %v, pending hint %v", m.tsReferences != nil, m.tsWords[path] != nil, m.symbolHints[path] != nil)
			}
		})
	}
}
