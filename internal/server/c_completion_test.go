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

func TestCMemberCompletionDemand(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	const types = `typedef struct { int alpha, beta; } Value;
typedef struct Node Node;
typedef Node *Link;
struct Node { Link next; Value value; Value *(CONVENTION *get)(int); };`
	for name, contents := range map[string]string{
		"main.c":  "// disk",
		"api.h":   "#include \"types.h\"\n#define EXPORT(T) T\nEXPORT(Node *) head(void);\n#define DISCARD(T) int\nDISCARD(Node *) other(void);",
		"types.h": types,
		"other.h": "struct Node { int unrelated; };",
	} {
		if err := os.WriteFile(path(name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	var init params
	init.RootURI = fileURI(root)
	init.Options.IndexMode = onDemand
	init.Options.Languages = []string{"c"}
	init.Options.DisableCache = true
	if _, failure := s.initialize(init); failure != nil {
		t.Fatal(failure)
	}

	query := func(body, want string) {
		t.Helper()
		before, tail, _ := strings.Cut("#include \"api.h\"\nvoid f(Link node, Node **slot) { /* 🌱 */ "+body+"; }", "§")
		doc := document{URI: fileURI(path("main.c")), Version: 1, Text: before + tail}
		s.changeDocument("textDocument/didOpen", params{Document: doc})
		defer s.changeDocument("textDocument/didClose", params{Document: doc})
		for range 2 {
			result, failure := s.query(request{Method: "textDocument/completion"}, params{Document: doc, Position: syntax.Positions([]byte(doc.Text))(len(before))})
			if failure != nil {
				t.Fatal(failure)
			}
			var got []string
			for _, item := range result.([]protocol.Completion) {
				got = append(got, item.Label)
			}
			if !slices.Equal(got, strings.Fields(want)) || s.manifest.loaded != 3 {
				t.Fatalf("%s: got %v, want %q, loaded %d files", body, got, want, s.manifest.loaded)
			}
		}
	}
	query("node->next->§", "get next value")
	query("node->get(42)->§", "alpha beta")
	query("head()->next->value.a§", "alpha")
	query("Node items[4]; items[1 + 1].value.§", "alpha beta")
	query("(*slot)->value.§", "alpha beta")
	query("((Node *)0)->§", "get next value")
	query("{ int node; } node->v§; int node", "value")
	query("{ Value node; node.§; }", "alpha beta")
	query("{ int node; node->§; }", "")
	query("slot->§", "")
	query("node.§", "")
	query("node->get->§", "")
	query("unknown()->§", "")
	query("other()->§", "")
	query("node->value.b§", "beta")
	query("node->value.§", "alpha beta")
	s.changeDocument("textDocument/didOpen", params{Document: document{URI: fileURI(path("types.h")), Version: 2, Text: strings.Replace(types, "alpha, beta", "updated", 1)}})
	query("node->value.§", "updated")
}
