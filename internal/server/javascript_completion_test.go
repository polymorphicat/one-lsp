package server

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

func TestJavaScriptMemberCompletion(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.js", "// disk")
	write("model.js", "exports.create = () => ({title:'local'}); const hidden = 1;")
	write("jsconfig.json", `{"compilerOptions":{"checkJs":false,"target":"es2020"}}`)
	// Follow a busy dependency before the one needed at the cursor. A depth
	// first traversal would exhaust its budget before reaching model.js.
	var imports strings.Builder
	for i := range 40 {
		fmt.Fprintf(&imports, "require('./other%d');\n", i)
		write(fmt.Sprintf("other%d.js", i), "module.exports = {};")
	}
	write("busy.js", imports.String())

	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.IndexMode = onDemand
	init.Options.Languages = []string{"javascript"}
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	check := func(src, want string, absent ...string) {
		t.Helper()
		head, tail, ok := strings.Cut(src, "§")
		if !ok {
			t.Fatal("missing cursor")
		}
		doc := document{URI: fileURI(filepath.Join(root, "main.js")), Text: head + tail, Version: 1}
		p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(len(head))}
		s.changeDocument("textDocument/didOpen", p)
		defer func() {
			s.changeDocument("textDocument/didClose", p)
			if s.manifest.lastTS != nil {
				t.Fatal("retained completion history after close")
			}
		}()
		for range 2 {
			r, failure := s.query(request{Method: "textDocument/completion"}, p)
			if failure != nil {
				t.Fatal(failure)
			}
			items, _ := r.([]protocol.Completion)
			if len(items) == 0 || items[0].Label != want {
				t.Fatalf("wanted %s for %s, got %v", want, src, items[:min(5, len(items))])
			}
			for i, item := range items {
				if i > 0 && item.SortText <= items[i-1].SortText {
					t.Fatalf("lost prefix order for %s: %v", src, item)
				}
				if slices.Contains(absent, item.Label) {
					t.Fatalf("unexpected %s for %s", item.Label, src)
				}
			}
		}
		if want == "title" && (s.manifest.lastTS == nil || len(s.manifest.lastTS.inputs) > 25 || s.manifest.loaded > 3) {
			t.Fatalf("unexpected input graph, %d indexed", s.manifest.loaded)
		}
	}
	const src = "require('./busy'); const {create: make}=require('./model'); const unrelated='🌳'; make()?.ti§"
	check(src, "title", "hidden", "unrelated", "create")
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: fileURI(filepath.Join(root, "model.js")), Text: "exports.create = () => ({timer:1});", Version: 1}})
	check(src, "timer", "title", "unrelated")
	check("const unrelated = 0; const { cr§ } = require('./model');", "create", "unrelated", "timer")
	check("/** @type {Map<string,{order:number}>} */\nconst cache=new Map(); const entry=cache.get('🌳'); if (entry) entry.or§", "order", "entry", "cache", "size")
	check("const keys = new Set([2]); keys[Symbol.iterator]().ne§", "next", "keys", "add")
	check("import {create as load} from './model.js'; const p=load(); p.ti§", "timer", "title", "load")
	check("const localName = 3; function work(){ return localN§; }", "localName", "timer")
}

func TestJavaScriptCallPrefixAndUndo(t *testing.T) {
	root := t.TempDir()
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.IndexMode = onDemand
	init.Options.Languages = []string{"javascript"}
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	doc := document{URI: fileURI(filepath.Join(root, "main.js")), Version: 1}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	query := func(prefix string) []protocol.Completion {
		t.Helper()
		const head = "const obj = {add(){return 1}, append(){return 2}, other:3}; /** unrelated */\n/** @returns {number} */ function f(){return obj."
		doc.Version++
		doc.Text = head + prefix + "()}"
		p := params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(len(head) + len(prefix))}
		p.Changes = []struct {
			Text string `json:"text"`
		}{{doc.Text}}
		s.changeDocument("textDocument/didChange", p)
		result, failure := s.query(request{Method: "textDocument/completion"}, p)
		if failure != nil {
			t.Fatal(failure)
		}
		return result.([]protocol.Completion)
	}
	if got := query("a"); len(got) != 3 {
		t.Fatalf("unexpected members %v", got)
	}
	first := s.manifest.lastTS
	if first == nil || !first.extend {
		t.Fatal("typed call did not allow prefix reuse")
	}
	query("o")
	got := query("ap")
	if first != s.manifest.lastTS || len(got) != 3 || got[0].Label != "append" {
		t.Fatalf("wrong result after undo %v", got)
	}
	s.manifest.lastTS = nil
	if fresh := query("ap"); !reflect.DeepEqual(fresh, got) {
		t.Fatal("incremental JS differs from fresh completion")
	}
}
