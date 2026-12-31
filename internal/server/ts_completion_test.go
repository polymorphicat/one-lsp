package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestTypeScriptContextualCompletion(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.ts")
	dep := filepath.Join(root, "page.ts")
	for name, text := range map[string]string{
		path: "// disk",
		dep:  "export interface Page<T> { entries:T[]; title:string }; export const fromDisk = 1; const hidden = 2;",
	} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root)
	query := func(source, want string, absent ...string) {
		t.Helper()
		text, tail, ok := strings.Cut(source, "§")
		if !ok {
			t.Fatal("missing cursor")
		}
		doc := document{URI: fileURI(path), Text: text + tail, Version: 1}
		s.changeDocument("textDocument/didOpen", params{Document: doc})
		defer s.changeDocument("textDocument/didClose", params{Document: doc})
		for range 2 {
			result, failure := s.query(request{Method: "textDocument/completion"}, params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(len(text))})
			if failure != nil {
				t.Fatal(failure)
			}
			got := result.([]protocol.Completion)
			if len(got) == 0 || len(got) > 256 || got[0].Label != want {
				t.Fatalf("want %s first for %s: %v", want, source, got[:min(3, len(got))])
			}
			for _, item := range got {
				if slices.Contains(absent, item.Label) {
					t.Fatalf("unexpected %q in %v", item.Label, got)
				}
			}
		}
	}
	const head = "import type {Page} from './page.js'; "
	query(head+"function make<T>():Page<T> { return { title:'🌳', ent§: [] }; }", "entries", "title", "fromDisk")
	query(head+"function f(page: Page<number>) { const { ent§ } = page; }", "entries", "fromDisk")
	const named = "import {Page, fr§} from './page.js';"
	query(named, "fromDisk", "hidden", "Page")
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: fileURI(dep), Version: 2, Text: "export interface Page<T> {}; export const fromOverlay = 2;"}})
	query(named, "fromOverlay", "fromDisk", "Page")

	var wide strings.Builder
	wide.WriteString("declare const value: {")
	for i := 0; i < 320; i++ {
		fmt.Fprintf(&wide, "aa%03d:number;", i)
	}
	wide.WriteString("zzTarget:boolean}; value.zzT§")
	query(wide.String(), "zzTarget")
}

func TestTypeScriptFormatter(t *testing.T) {
	for _, tc := range []struct {
		path, src, want string
		spaces          bool
	}{
		{"/a.ts", "function f<T>(v:T){\r\nif(v){\r\n return g('🌳',v );\r\n}\r\n}", "function f<T>(v: T) {\r\n  if (v) {\r\n    return g('🌳', v);\r\n  }\r\n}", true},
		{"/a.tsx", "const elem=<p>Hello  world {fn(  2,1 )}</p>", "const elem = <p>Hello  world {fn(2, 1)}</p>", true},
		{"/a.js", "if(enabled){\n  const x=fn('a , b',/x{1,2}/); // as  is\n}", "if (enabled) {\n\tconst x = fn('a , b', /x{1,2}/); // as  is\n}", false},
	} {
		got := tc.src
		edits, ok := formatTypeScript(tc.path, got, 2, tc.spaces)
		if !ok {
			t.Errorf("rejected %s", tc.path)
			continue
		}
		for i := len(edits) - 1; i >= 0; i-- {
			e := edits[i]
			a, _ := protocol.Offset(got, e.Range.Start)
			b, _ := protocol.Offset(got, e.Range.End)
			got = got[:a] + e.NewText + got[b:]
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
		if more, ok := formatTypeScript(tc.path, got, 2, tc.spaces); !ok || len(more) > 0 {
			t.Errorf("non-idempotent %v", more)
		}
	}
	if _, ok := formatTypeScript("/a.ts", "const a=fn( 1,2", 2, true); ok {
		t.Error("formatted invalid source")
	}
}

func TestTypeScriptCompletionCacheInvalidation(t *testing.T) {
	root := t.TempDir()
	name := filepath.ToSlash(filepath.Join(root, "main.ts"))
	other := filepath.Join(root, "dep.ts")
	in := &tsInput{loaded: map[string]string{name: "a.", filepath.ToSlash(other): "old"}}
	entry := rememberTSCompletion(in, name, 2, tsbridge.MemberResult{})
	dep := "old"
	v := &typeView{
		ctx: t.Context(), roots: []string{root}, manifest: newManifest(onDemand),
		read:      func(string) []byte { return []byte(dep) },
		hasConfig: func(string) bool { return false },
	}
	v.manifest.discover(other)
	matches := func() bool { return entry.matches(v, name, 2, in.loaded[name], false) }
	if !matches() {
		t.Fatal("unchanged document missed")
	}
	dep = "new"
	if matches() {
		t.Fatal("reused stale dependency without watcher notification")
	}
	dep = "old"
	v.hasConfig = func(string) bool { return true }
	if matches() {
		t.Fatal("reused completion after introducing config")
	}
	v.hasConfig = func(string) bool { return false }
	in.loaded[name] = "b."
	if matches() {
		t.Fatal("reused completion after same-length edit")
	}
	in.loaded[name] = "a."
	config := filepath.ToSlash(filepath.Join(root, "tsconfig.json"))
	in.configs = []string{config}
	in.loaded[config] = "old"
	v.hasConfig = func(string) bool { return true }
	entry = rememberTSCompletion(in, name, 2, tsbridge.MemberResult{})
	if !matches() {
		t.Fatal("unchanged config missed")
	}
	v.read = func(path string) []byte {
		if filepath.ToSlash(path) == config {
			return []byte("new")
		}
		return []byte(dep)
	}
	if matches() {
		t.Fatal("reused completion after config edit")
	}
	m := v.manifest
	m.lastTS = entry
	m.discover("new.ts")
	if m.lastTS != nil {
		t.Fatal("new resolution candidate did not invalidate completion")
	}
	m.lastTS = entry
	m.forget("new.ts")
	if m.lastTS != nil {
		t.Fatal("removed resolution candidate did not invalidate completion")
	}
}

func TestTypeScriptMemberPrefixTyping(t *testing.T) {
	root := t.TempDir()
	dep := filepath.Join(root, "model.ts")
	if err := os.WriteFile(dep, []byte("export interface Model { alpha():void; delay():void; delete():void; other:number }"), 0600); err != nil {
		t.Fatal(err)
	}
	s := tsSession(t, root)
	doc := document{URI: fileURI(filepath.Join(root, "main.ts")), Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	complete := func(source string) []protocol.Completion {
		t.Helper()
		head, tail, found := strings.Cut(source, "§")
		if !found {
			t.Fatal("missing cursor")
		}
		doc.Version++
		p := params{Document: doc, Position: syntax.Positions([]byte(head + tail))(len(head))}
		p.Changes = []struct {
			Text string `json:"text"`
		}{{head + tail}}
		s.changeDocument("textDocument/didChange", p)
		reply, failure := s.query(request{Method: "textDocument/completion"}, p)
		if failure != nil {
			t.Fatal(failure)
		}
		return reply.([]protocol.Completion)
	}

	const head = "import type {Model} from './model'; declare const model: Model; /*🌳*/ model?."
	if got := complete(head + "d§();"); len(got) != 4 || got[0].Label != "delay" {
		t.Fatal(got)
	}
	first := s.manifest.lastTS
	for _, prefix := range []string{"de", "del", "dele", "delet", "delete"} {
		source := head + prefix + "§();"
		got := complete(source)
		if first == nil || first != s.manifest.lastTS {
			t.Fatalf("rebuilt the graph at %q", prefix)
		}
		s.manifest.lastTS = nil
		fresh := complete(source)
		if !reflect.DeepEqual(got, fresh) {
			t.Fatalf("%q: cached %v, fresh %v", prefix, got, fresh)
		}
		s.manifest.lastTS = first
	}
	s.changeDocument("textDocument/didOpen", params{Document: document{
		URI: fileURI(dep), Version: 1, Text: "export interface Model { delegate():void }",
	}})
	if got := complete(head + "dele§();"); len(got) != 1 || got[0].Label != "delegate" {
		t.Fatalf("stale dependency: %v", got)
	}

	var wide strings.Builder
	wide.WriteString("declare const obj: {")
	for i := range 260 {
		fmt.Fprintf(&wide, "a%03d:number;", i)
	}
	wide.WriteString("aTarget:number}; obj.")
	if got := complete(wide.String() + "a§;"); len(got) != 256 || slices.ContainsFunc(got, func(c protocol.Completion) bool { return c.Label == "aTarget" }) {
		t.Fatalf("expected truncated list, got %d entries", len(got))
	}
	if got := complete(wide.String() + "aT§;"); len(got) != 256 || got[0].Label != "aTarget" {
		t.Fatalf("lost a member beyond the original cutoff: %v", got[:min(3, len(got))])
	}
}

func TestTypeScriptPrefixInvalidation(t *testing.T) {
	root := t.TempDir()
	name := filepath.ToSlash(filepath.Join(root, "main.ts"))
	in := &tsInput{loaded: map[string]string{name: "x.a();"}}
	v := &typeView{ctx: t.Context(), roots: []string{root}, hasConfig: func(string) bool { return false }}
	entry := rememberTSCompletion(in, name, 3, tsbridge.MemberResult{MemberOrder: []tsbridge.Candidate{{Label: "abc"}}})
	for _, test := range []struct {
		text     string
		offset   int
		js, want bool
	}{
		{"x.ab();", 4, false, true},
		{"x.a界();", 6, false, true},
		{"x.ab();", 4, true, false},
		{"y.ab();", 4, false, false},
		{"x.ab(1);", 4, false, false},
		{"x.a.b();", 5, false, false},
		{"x.a();", 4, false, false},
		{"x.ax();", 3, false, false},
		{"x.ab();", 2, false, false},
	} {
		if got := entry.matches(v, name, test.offset, test.text, test.js); got != test.want {
			t.Errorf("%+v: matched %t", test, got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	v.ctx = ctx
	if entry.matches(v, name, 4, "x.ab();", false) {
		t.Fatal("cache hit after cancellation")
	}
}

// Two clients see the same version on disk but submit different, equally
// long dependency contents. Alternate callers and compare with a cold lookup.
func TestEditorCompletionVersions(t *testing.T) {
	for _, tc := range []struct{ lang, ext string }{
		{"javascript", ".js"}, {"typescript", ".ts"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			root := t.TempDir()
			main, dep := filepath.Join(root, "main"+tc.ext), filepath.Join(root, "model"+tc.ext)
			write := func(name, text string) {
				t.Helper()
				if err := os.WriteFile(name, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			model := func(label string) string { return "export const data={" + label + ":1};" }
			write(dep, model("first"))
			write(main, "// disk")
			pool := &Pool{}
			client := func() *session {
				t.Helper()
				s := &session{workspace: *memoryWorkspace(pool)}
				t.Cleanup(s.close)
				var init params
				init.RootURI = fileURI(root)
				init.Options.IndexMode = onDemand
				init.Options.Languages = []string{tc.lang}
				init.Options.DisableCache = true
				if _, failure := s.initialize(init); failure != nil {
					t.Fatal(failure)
				}
				for _, name := range []string{main, dep} {
					d := document{URI: fileURI(name), Version: 1, Text: model("first")}
					s.changeDocument("textDocument/didOpen", params{Document: d})
				}
				return s
			}
			change := func(s *session, path, text string) params {
				t.Helper()
				doc := s.open[fileURI(path)]
				doc.Version++
				p := params{Document: doc, Position: protocol.Position{Character: uint32(len(text))}}
				p.Changes = []struct {
					Text string `json:"text"`
				}{{text}}
				s.changeDocument("textDocument/didChange", p)
				return p
			}
			complete := func(s *session, prefix, want string) {
				t.Helper()
				text := "import {data} from './model'; data." + prefix
				p := change(s, main, text)
				res, failure := s.query(request{Method: "textDocument/completion"}, p)
				items, _ := res.([]protocol.Completion)
				if failure != nil || len(items) != 1 || items[0].Label != want {
					t.Fatalf("want %q, got %v (%v)", want, res, failure)
				}
				if s.manifest.tsEditor == nil {
					t.Fatal("missing active file set")
				}
			}
			a, b := client(), client()
			complete(a, "f", "first")
			complete(b, "f", "first")
			editor := a.manifest.tsEditor
			if editor == b.manifest.tsEditor {
				t.Fatal("shared mutable compiler state")
			}
			change(a, dep, model("final"))
			complete(a, "fi", "final")
			complete(b, "fi", "first")
			change(b, dep, model("fifth"))
			complete(b, "fif", "fifth")
			complete(a, "fin", "final")
			if a.manifest.tsEditor != editor {
				t.Fatal("rebuilt the file list on a content change")
			}
			closeDoc := func(s *session, path string) {
				s.changeDocument("textDocument/didClose", params{Document: document{URI: fileURI(path)}})
				if s.manifest.tsEditor != nil || s.manifest.lastTS != nil {
					t.Fatal("closed document retained dependency trees or results")
				}
			}
			closeDoc(a, dep)
			complete(a, "fi", "first")
			closeDoc(a, main)
			complete(b, "fi", "fifth")
			b.manifest.discover(filepath.Join(root, "new"+tc.ext))
			if b.manifest.tsEditor != nil || b.manifest.lastTS != nil {
				t.Fatal("new resolution candidate did not invalidate both caches")
			}
			complete(b, "fif", "fifth")
			b.manifest.forget(filepath.Join(root, "new"+tc.ext))
			if b.manifest.tsEditor != nil {
				t.Fatal("removed source retained a stale file list")
			}
		})
	}
}

func TestEditorFileSetScope(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "index.ts")
	sub := filepath.Join(root, "nested")
	other := filepath.Join(sub, "private.ts")
	m := newManifest(onDemand)
	m.discover(main)
	m.discover(other)
	view := typeView{roots: []string{root}, manifest: m}
	first := view.tsFiles(root, nil)
	m.tsEditor = &tsEditor{root: root, roots: slices.Clone(view.roots), files: first}
	if view.tsFiles(root, nil) != first || !first.Contains(filepath.ToSlash(other)) {
		t.Fatal("did not reuse names in the same scope")
	}
	config := filepath.ToSlash(filepath.Join(root, "tsconfig.json"))
	if withConfig := view.tsFiles(root, []string{config}); withConfig == first || !withConfig.Contains(config) || first.Contains(config) {
		t.Fatal("configuration discovery reused or mutated the old scope")
	}
	view.roots = append(view.roots, sub)
	if view.tsFiles(root, nil).Contains(filepath.ToSlash(other)) || view.tsFiles(sub, nil).Contains(filepath.ToSlash(main)) {
		t.Fatal("nested roots leaked through a reused file list")
	}
}

func TestCompletionHistory(t *testing.T) {
	root := t.TempDir()
	name := filepath.ToSlash(filepath.Join(root, "main.ts"))
	dep := filepath.ToSlash(filepath.Join(root, "dep.ts"))
	m := newManifest(onDemand)
	m.discover(filepath.FromSlash(dep))
	value := "old"
	v := &typeView{ctx: t.Context(), roots: []string{root}, manifest: m,
		hasConfig: func(string) bool { return false },
		read:      func(string) []byte { return []byte(value) },
	}
	add := func(text string, label string) {
		in := &tsInput{loaded: map[string]string{name: text, dep: value}}
		result := tsbridge.MemberResult{Items: []tsbridge.Candidate{{Label: label}}}
		m.storeCompletion(rememberTSCompletion(in, name, len(text), result), true)
	}
	get := func(text string) *tsCompletion { return m.recentCompletion(v, name, len(text), text, false) }
	check := func(want ...string) {
		t.Helper()
		var got []string
		cost := 0
		for c := m.lastTS; c != nil; c = c.older {
			cost += c.cost
			got = append(got, c.items[0].Label)
			if len(got) > tsCompletionLimit || cost > tsCompletionBudget {
				t.Fatal("history exceeded bounds or formed a cycle")
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %d cached labels, want %d in order", len(got), len(want))
		}
	}
	for _, key := range []string{"a", "b", "c", "d"} {
		add(key+".", key)
	}
	if get("b.") == nil {
		t.Fatal("revisit missed")
	}
	add("e.", "e")
	check("e", "b", "d", "c")
	if get("a.") != nil {
		t.Fatal("least recently used entry survived")
	}
	value = "new"
	if get("b.") != nil {
		t.Fatal("reused an older result after silent dependency change")
	}
	add("b.", "new")
	check("new", "e", "d", "c")
	value = "old"
	if get("b.") != nil {
		t.Fatal("old dependency version not evicted")
	}
	large := strings.Repeat("z", tsCompletionBudget/2)
	add("x.", large)
	add("y.", large)
	check(large)
	m.closeTSEditor(filepath.FromSlash(name))
	check()
}
