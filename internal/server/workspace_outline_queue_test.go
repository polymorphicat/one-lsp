package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func symbolQueueFrame(t *testing.T, id int, method string, p obj) incoming {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	f := incoming{req: request{Method: method, Params: raw}}
	if id != 0 {
		f.req.ID = json.RawMessage(fmt.Sprint(id))
	}
	return f
}

// Use the real session and ordinary providers. The unsaved open version
// differs from disk on both sides of the change barrier.
func TestWorkspaceOutlineBurst(t *testing.T) {
	for _, hierarchy := range []bool{true, false} {
		t.Run(fmt.Sprint("hierarchy=", hierarchy), func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			uri := write("main.ts", "export class DiskOnly {}")
			for i := range 48 {
				write(fmt.Sprintf("other%d.ts", i), fmt.Sprintf("export class Candidate%d {}", i))
			}
			in := make(chan incoming, 20)
			completed := map[int]int{}
			send := func(id int, method string, p obj) {
				f := symbolQueueFrame(t, id, method, p)
				if id > 1 && method != "shutdown" {
					ctx, cancel := context.WithCancel(t.Context())
					if id == 8 {
						cancel()
					}
					f.ctx = ctx
					f.done = func() { completed[id]++; cancel() }
				}
				in <- f
			}
			send(1, "initialize", obj{"rootUri": fileURI(root),
				"initializationOptions": obj{"indexMode": "onDemand", "languages": []string{"typescript"}, "disableIndexCache": true},
				"capabilities":          obj{"textDocument": obj{"documentSymbol": obj{"hierarchicalDocumentSymbolSupport": hierarchy}}},
			})
			send(0, "initialized", obj{})
			send(0, "textDocument/didOpen", obj{"textDocument": document{URI: uri, Text: "export class BeforeEdit {}", Version: 1}})
			doc := obj{"textDocument": obj{"uri": uri}}
			send(2, "workspace/symbol", obj{"query": "BeforeEdit"})
			send(3, "textDocument/documentSymbol", doc)
			send(4, "workspace/symbol", obj{"query": "Candidate"})
			send(5, "textDocument/documentSymbol", doc)
			send(0, "textDocument/didChange", obj{"textDocument": document{URI: uri, Version: 2}, "contentChanges": []obj{{"text": "export class AfterEdit {}"}}})
			send(6, "textDocument/documentSymbol", doc)
			send(7, "workspace/symbol", obj{"query": "AfterEdit"})
			send(8, "textDocument/documentSymbol", doc)
			send(9, "shutdown", nil)
			send(0, "exit", nil)

			var out bytes.Buffer
			if err := serveWorkspace(t.Context(), in, &out, Options{}); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(&out)
			var order []int
			for {
				data, err := readMessage(reader)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				var msg struct {
					ID     int
					Result json.RawMessage
					Error  *rpcError
				}
				if err := json.Unmarshal(data, &msg); err != nil {
					t.Fatal(err)
				}
				if msg.ID == 0 {
					continue
				}
				order = append(order, msg.ID)
				if msg.ID == 8 {
					if msg.Error == nil || msg.Error.Code != -32800 {
						t.Fatalf("lost cancellation %s", data)
					}
					continue
				}
				if msg.Error != nil {
					t.Fatalf("unexpected error %s", data)
				}
				if msg.ID == 1 || msg.ID == 9 {
					continue
				}
				var items []struct{ Name string }
				if err := json.Unmarshal(msg.Result, &items); err != nil {
					t.Fatal(err)
				}
				if msg.ID == 4 {
					if len(items) != 48 {
						t.Fatalf("workspace produced %d candidates", len(items))
					}
				} else {
					want := "BeforeEdit"
					if msg.ID >= 6 {
						want = "AfterEdit"
					}
					if len(items) != 1 || items[0].Name != want {
						t.Fatalf("stale answer %s", data)
					}
				}
			}
			want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9}
			if hierarchy {
				want = []int{1, 3, 5, 2, 4, 6, 7, 8, 9}
			}
			if !slices.Equal(order, want) {
				t.Fatalf("order %v, want %v", order, want)
			}
			for i := 2; i <= 8; i++ {
				if completed[i] != 1 {
					t.Fatalf("request %d finished %d times", i, completed[i])
				}
			}
		})
	}
}

func outlineInputs(t *testing.T) (*session, incoming, incoming) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "open.js")
	uri := fileURI(path)
	m := newManifest(onDemand)
	for i := range 48 {
		m.discover(filepath.Join(root, fmt.Sprintf("other%d.js", i)))
	}
	m.discover(path)
	m.mark(path, protocol.Parsed)
	d := document{URI: uri, Text: "export const active = 1", Version: 1, parseState: protocol.Parsed}
	s := &session{initialized: true, hierarchicalSymbols: true, workspace: workspace{
		roots: []string{root}, languages: []string{"javascript"}, manifest: m, open: map[string]document{uri: d},
	}}
	return s, symbolQueueFrame(t, 1, "workspace/symbol", obj{"query": "active"}),
		symbolQueueFrame(t, 2, "textDocument/documentSymbol", obj{"textDocument": obj{"uri": uri}})
}

func TestWorkspaceOutlineBarriers(t *testing.T) {
	s, search, doc := outlineInputs(t)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, method := range []string{"textDocument/didChange", "textDocument/didClose", "textDocument/didSave", "workspace/didChangeWatchedFiles", "$/cancelRequest", "shutdown", "exit", "textDocument/definition", "textDocument/references"} {
		t.Run(method, func(t *testing.T) {
			testOutlineBarrier(t, s, search, doc, symbolQueueFrame(t, 7, method, obj{}))
		})
	}
	for _, id := range []string{"", "null", "1.23", "1e3", "-2147483649", "2147483648", "true", "\"bad"} {
		bad := doc
		bad.req.ID = json.RawMessage(id)
		testOutlineBarrier(t, s, search, doc, bad)
	}
	for _, id := range []string{"-2147483648", "2147483647", "\"opaque\""} {
		if !outlineRequestID(json.RawMessage(id)) {
			t.Errorf("valid id rejected: %s", id)
		}
	}
	for _, bad := range []incoming{
		{err: io.EOF}, {invalid: true}, {req: doc.req, taken: make(chan struct{})}, {req: doc.req, ctx: cancelled},
		{req: request{ID: doc.req.ID, Method: doc.req.Method, Params: json.RawMessage("{")}},
		symbolQueueFrame(t, 3, doc.req.Method, obj{"textDocument": obj{"uri": "file:///closed.js"}}),
		symbolQueueFrame(t, 3, search.req.Method, obj{"query": strings.Repeat("x", maxDeferredFrameSize)}),
		symbolQueueFrame(t, 3, search.req.Method, obj{"query": "active", "workDoneToken": 4}),
		symbolQueueFrame(t, 3, search.req.Method, obj{"query": "active", "partialResultToken": 4}),
		symbolQueueFrame(t, 3, search.req.Method, obj{"query": ""}),
	} {
		testOutlineBarrier(t, s, search, doc, bad)
	}
}

func testOutlineBarrier(t *testing.T, s *session, search, doc, barrier incoming) {
	t.Helper()
	in := make(chan incoming, 4)
	in <- doc
	in <- barrier
	in <- doc
	q := interactiveReads{messages: in}
	head := q.beforeWorkspaceSearch(s, search)
	if string(head.req.ID) != "2" || q.pending == nil || len(in) != 1 {
		t.Fatalf("crossed barrier %s", barrier.req.Method)
	}
	before, ok := q.queued()
	if !ok || string(before.req.ID) != "1" {
		t.Fatal("lost workspace search")
	}
	next, ok := q.queued()
	if !ok || next.taken != barrier.taken || next.req.Method != barrier.req.Method || next.err != barrier.err || next.invalid != barrier.invalid {
		t.Fatal("lost barrier")
	}
}

func TestWorkspaceOutlineBudgets(t *testing.T) {
	s, search, doc := outlineInputs(t)
	in := make(chan incoming, maxDeferredReferences+2)
	for i := range cap(in) {
		f := doc
		f.req.ID = json.RawMessage(fmt.Sprint(i + 2))
		in <- f
	}
	q := interactiveReads{messages: in}
	first := q.beforeWorkspaceSearch(s, search)
	if string(first.req.ID) != "2" || len(in) != 3 || len(q.references) != maxDeferredReferences-1 {
		t.Fatal("frame window changed")
	}
	for i := 3; i <= maxDeferredReferences; i++ {
		f, ok := q.queued()
		if !ok || string(f.req.ID) != fmt.Sprint(i) {
			t.Fatal("outline order changed")
		}
	}
	if f, ok := q.queued(); !ok || string(f.req.ID) != "1" {
		t.Fatal("lost deferred search")
	}
	for uri, d := range s.open {
		d.Text = strings.Repeat(" ", maxQueuedOutlineBytes/2+1)
		s.open[uri] = d
	}
	in = make(chan incoming, 3)
	in <- doc
	in <- doc
	in <- doc
	q = interactiveReads{messages: in}
	if head := q.beforeWorkspaceSearch(s, search); string(head.req.ID) != "2" || len(in) != 1 || q.pending == nil {
		t.Fatal("did not apply total outline byte limit")
	}
}
