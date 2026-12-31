//go:build rust_analyzer

package rust

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type completionItem struct {
	FilterText, SortText string
	Kind                 int
	TextEdit             protocol.TextEdit
}

// Load once and send each case as an unsaved edit. The cursor marker may
// split an identifier, including after a non-BMP character on the same line.
func completionFixture(t *testing.T, sdk string) func(string) ([]completionItem, bool) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "main.rs")
	var e Engine
	if err := e.Load(root, path, []string{path}, func(string) ([]byte, error) { return []byte("fn main(){}"), nil }, sdk); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return func(src string) ([]completionItem, bool) {
		t.Helper()
		before, after, ok := strings.Cut(src, "§")
		if !ok {
			t.Fatal("missing cursor")
		}
		line := before[strings.LastIndexByte(before, '\n')+1:]
		pos := protocol.Position{Line: uint32(strings.Count(before, "\n")), Character: uint32(len(utf16.Encode([]rune(line))))}
		e.Change(path, before+after)
		raw, check := e.Query(path, Request{Method: "textDocument/completion", Position: pos})
		var list struct {
			Items        []completionItem
			IsIncomplete bool
		}
		if json.Unmarshal(raw, &list) != nil && json.Unmarshal(raw, &list.Items) != nil {
			t.Fatalf("bad completions: %s %+v", raw, check)
		}
		return list.Items, list.IsIncomplete
	}
}

func TestRustCompletionRanksBeforeLimit(t *testing.T) {
	complete := completionFixture(t, "")
	var src strings.Builder
	src.WriteString("struct Large {")
	for i := range 240 {
		fmt.Fprintf(&src, "field_%03d: u8,", i)
	}
	src.WriteString("zebra: u8, r#type: bool }\nfn f(x: Large) { let _ = \"🍓\"; x.")
	for _, tc := range []struct{ typed, want string }{
		{"ze§st", "zebra"},
		{"r#ty§", "r#type"},
		{"field_232§", "field_232"},
	} {
		text := src.String() + tc.typed + "; }"
		items, incomplete := complete(text)
		if !incomplete || len(items) != 200 {
			t.Fatalf("expected truncated list, got %d items, incomplete=%v", len(items), incomplete)
		}
		if items[0].Kind != 5 || items[0].SortText == "" || items[0].SortText >= items[1].SortText {
			t.Fatalf("missing field kind or client sort order: %+v", items[:2])
		}
		edit := items[0].TextEdit
		plain := strings.Replace(text, "§", "", 1)
		start, ok := protocol.Offset(plain, edit.Range.Start)
		end, okEnd := protocol.Offset(plain, edit.Range.End)
		if !ok || !okEnd || start > end || plain[:start]+edit.NewText+plain[end:] != src.String()+tc.want+"; }" {
			t.Fatalf("%s: incorrect replacement %+v", tc.typed, items[0])
		}
	}
}

func TestRustCompletionExpectedType(t *testing.T) {
	complete := completionFixture(t, "")
	items, _ := complete("struct Data { amount_bool: bool, amount_int: u32 }\nfn f(x: Data) { let n: u32 = x.am§; }")
	if len(items) < 2 || items[0].FilterText != "amount_int" || items[1].FilterText != "amount_bool" {
		t.Fatalf("expected type should break prefix ties: %v", items)
	}
}

func TestRustChainedCompletions(t *testing.T) {
	sdk := SDK()
	if _, err := os.Stat(filepath.Join(sdk, "core/src/lib.rs")); sdk == "" || err != nil {
		t.Skip("rust-src unavailable")
	}
	complete := completionFixture(t, sdk)
	const fetch = "async fn fetch() -> Option<u8> { None }\n"
	for _, tc := range []struct{ code, want string }{
		{"async fn f() { fetch().is_so§(); }", "await.is_some"},
		{"fn f() { async { fetch().is_so§(); }; }", "await.is_some"},
	} {
		items, _ := complete(fetch + tc.code)
		if len(items) == 0 || items[0].Kind != 2 || items[0].TextEdit.NewText != tc.want {
			t.Fatalf("%s: expected %q, got %v", tc.code, tc.want, items[:min(3, len(items))])
		}
	}
	// Slices have directly callable ma* methods. Keep both direct and
	// iterator suggestions when just the prefix is known.
	items, _ := complete(fetch + "fn f(data: &[u8]) { data.ma§(|n| n + 1); }")
	for _, want := range []string{"make_ascii_lowercase", "iter().map"} {
		if !slices.ContainsFunc(items, func(it completionItem) bool { return it.TextEdit.NewText == want }) {
			t.Errorf("missing %s on borrowed slice", want)
		}
	}
	items, _ = complete(fetch + "async fn f() { let _ = || fetch().is_so§(); }")
	for _, it := range items {
		if strings.HasPrefix(it.TextEdit.NewText, "await.") {
			t.Fatalf("invalid await in synchronous closure: %+v", it)
		}
	}
}
