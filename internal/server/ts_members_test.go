package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

const tsUnion = "export type Event<T> =\n | { type: 'count'; data: T }\n | { type: 'error'; data: string; message: string };"
const tsUse = `import type { Event as Item } from './types';
export function show(item: Item<number>) {
    if (item.type === 'count') return /*🌳*/ item.data.toFixed(2);
    return item.data.toUpperCase();
}
const other = {data: true};
void other.data;
`

func tsSession(t testing.TB, root string, languages ...string) *session {
	t.Helper()
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.IndexMode = onDemand
	if len(languages) == 0 {
		languages = []string{"typescript"}
	}
	init.Options.Languages = languages
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}
	return s
}

func TestTypeScriptMemberNarrowing(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "types.ts")
	main := filepath.Join(root, "show.ts")
	for path, body := range map[string]string{target: tsUnion, main: "// stale disk input"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := tsSession(t, root)
	doc := document{URI: fileURI(main), Version: 4, Text: tsUse}
	s.changeDocument("textDocument/didOpen", params{Document: doc})
	query := func(method string, p params) any {
		t.Helper()
		result, failure := s.query(request{Method: "textDocument/" + method}, p)
		if failure != nil {
			t.Fatalf("%s: %v", method, failure)
		}
		return result
	}
	pos := syntax.Positions([]byte(tsUse))
	for i, method := range []string{"toFixed", "toUpperCase"} {
		offset := strings.Index(tsUse, "data."+method)
		p := params{Document: doc, Position: pos(offset + 1)}
		got := query("definition", p).([]protocol.Location)
		if len(got) != 1 || got[0].URI != fileURI(target) || got[0].Range.Start.Line != uint32(i+1) {
			t.Fatalf("%s: %v", method, got)
		}
		hover, ok := query("hover", p).(protocol.Hover)
		if !ok || !strings.Contains(hover.Contents, []string{"number", "string"}[i]) || hover.Range.Start != pos(offset) {
			t.Fatal(hover)
		}
		p.Position = pos(offset + len("data."))
		items := query("completion", p).([]protocol.Completion)
		for _, label := range []string{"toFixed", "toUpperCase"} {
			if found := slices.ContainsFunc(items, func(c protocol.Completion) bool { return c.Label == label }); found != (method == label) {
				t.Fatalf("%s: %v", method, items)
			}
		}
	}
	p := params{Document: doc, Position: pos(strings.Index(tsUse, "data.toFixed"))}
	for _, include := range []bool{false, true} {
		p.Context.IncludeDeclaration = include
		got := query("references", p).([]protocol.Location)
		want := 2
		if include {
			want = 4
		}
		if len(got) != want {
			t.Fatal(got)
		}
		for _, site := range got {
			if site.Range.Start.Line > 3 {
				t.Fatal("incorrectly included unrelated property", site)
			}
		}
	}
	if r := query("prepareRename", p); r == nil || r.(obj)["placeholder"] != "data" {
		t.Fatal(r)
	}
	p.NewName = "payload"
	edits := query("rename", p).(obj)["changes"].(map[string][]protocol.TextEdit)
	if len(edits) != 2 || len(edits[fileURI(target)]) != 2 || len(edits[doc.URI]) != 2 {
		t.Fatal(edits)
	}
	for i, edit := range edits[doc.URI] {
		if edit.NewText != "payload" || edit.Range.Start.Line != uint32(i+2) {
			t.Fatal(edit)
		}
	}
	reject := func(name string) {
		t.Helper()
		p.NewName = name
		if edit, failure := s.query(request{Method: "textDocument/rename"}, p); failure == nil || failure.Code != -32803 || edit != nil {
			t.Fatal(name, edit, failure)
		}
	}
	reject("message") // collision only in the other branch
	if err := os.WriteFile(target, []byte("// changed\n"+tsUnion), 0600); err != nil {
		t.Fatal(err)
	}
	reject("payload")
}

func TestSnapshotTypeScriptMemberOverlay(t *testing.T) {
	s, _ := createSnapshot(t, map[string]string{"types.ts": tsUnion, "use.ts": tsUse})
	uri := s.uri("types.ts")
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": uri, "version": 1, "text": "\n" + tsUnion}}, 0)
	q := snapshotQuery(s.uri("use.ts"), 3, 17)
	got := snapshotRequest(t, s, "textDocument/definition", q, 0).([]protocol.Location)
	if len(got) != 1 || got[0].URI != uri || got[0].Range.Start.Line != 3 {
		t.Fatal(got)
	}
	uses := snapshotRequest(t, s, "textDocument/references", q, 0).([]protocol.Location)
	if len(uses) != 2 {
		t.Fatal(uses)
	}
	snapshotRequest(t, s, "textDocument/rename", q, -32601)
}

// Two simultaneous clients can have the very same paths with different
// overlays. Only the compiler's bundled declarations may be shared.
func TestTypeScriptMemberSessionIsolation(t *testing.T) {
	root := t.TempDir()
	for _, typ := range []string{"string", "number"} {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			s := tsSession(t, root)
			text := "declare const user: { id: " + typ + " }; user.id;"
			doc := document{URI: fileURI(filepath.Join(root, "main.ts")), Version: 1, Text: text}
			s.changeDocument("textDocument/didOpen", params{Document: doc})
			p := params{Document: doc, Position: protocol.Position{Character: uint32(strings.LastIndex(text, "id"))}}
			result, failure := s.query(request{Method: "textDocument/hover"}, p)
			if hover, ok := result.(protocol.Hover); failure != nil || !ok || !strings.Contains(hover.Contents, "id: "+typ) {
				t.Fatal(result, failure)
			}
		})
	}
}
