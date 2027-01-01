package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// All frames are ready before dispatch. This tests ordering at an actual
// batch boundary without modifying a checkout or sleeping in the test.
func TestScriptDefinitionBetweenReferenceBatches(t *testing.T) {
	for _, ext := range []string{".ts", ".js"} {
		t.Run(ext, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			for i := range tsFileLimit + 2 {
				write(fmt.Sprintf("file%d%s", i, ext), "export {}")
			}
			const model = "export class Store { keep(value) { return value } }"
			const use = "import { Store } from './api';\nnew Store().keep(1)"
			uri := write("api"+ext, model)
			caller := write("view"+ext, "export {}")
			write("other"+ext, "class Store { keep(value) {} }; new Store().keep(1)")
			messages := make(chan incoming, 16)
			completed := make(map[int]int)
			send := func(id int, method string, params obj) {
				t.Helper()
				raw, err := json.Marshal(params)
				if err != nil {
					t.Fatal(err)
				}
				frame := incoming{req: request{Method: method, Params: raw}}
				if id > 0 {
					frame.req.ID = json.RawMessage(fmt.Sprintf("%d", id))
					if method != "initialize" && method != "shutdown" {
						ctx, cancel := context.WithCancel(t.Context())
						if id == 4 {
							cancel()
						}
						frame.ctx = ctx
						frame.done = func() { completed[id]++; cancel() }
					}
				}
				messages <- frame
			}
			send(1, "initialize", obj{"rootUri": fileURI(root), "initializationOptions": obj{"languages": []string{"typescript", "javascript"}, "indexMode": "onDemand", "disableIndexCache": true}})
			send(0, "initialized", obj{})
			send(0, "textDocument/didOpen", obj{"textDocument": document{URI: caller, Text: use, Version: 1}})
			send(0, "textDocument/didOpen", obj{"textDocument": document{URI: uri, Text: model, Version: 1}})
			source := snapshotQuery(uri, 0, strings.Index(model, "keep"))
			target := snapshotQuery(caller, 1, strings.Index("new Store().keep(1)", "keep"))
			send(2, "textDocument/references", source)
			send(8, "textDocument/references", source)
			send(3, "textDocument/definition", target)
			send(9, "textDocument/references", source)
			send(10, "textDocument/definition", target)
			send(4, "textDocument/definition", target)
			send(0, "textDocument/didChange", obj{"textDocument": document{URI: caller, Version: 2}, "contentChanges": []obj{{"text": "export {}"}}})
			send(5, "textDocument/definition", target)
			send(6, "textDocument/references", source)
			send(7, "shutdown", nil)
			send(0, "exit", nil)
			var output bytes.Buffer
			if err := serveWorkspace(t.Context(), messages, &output, Options{}); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(&output)
			var order []int
			for {
				data, err := readMessage(reader)
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				var m struct {
					ID     int
					Result json.RawMessage
					Error  *rpcError
				}
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				if m.ID == 0 {
					continue
				}
				order = append(order, m.ID)
				if m.ID == 4 {
					if m.Error == nil || m.Error.Code != -32800 {
						t.Fatalf("missed cancellation %s", data)
					}
					continue
				}
				if m.Error != nil {
					t.Fatalf("query %d: %v", m.ID, m.Error)
				}
				if m.ID == 1 || m.ID == 7 {
					continue
				}
				var hits []protocol.Location
				if err := json.Unmarshal(m.Result, &hits); err != nil {
					t.Fatal(err)
				}
				switch m.ID {
				case 2, 8, 9:
					if len(hits) != 1 || hits[0].URI != caller || hits[0].Range.Start.Line != 1 {
						t.Fatalf("pre-edit references %v", hits)
					}
				case 3, 10:
					if len(hits) != 1 || hits[0].URI != uri || hits[0].Range.Start.Character != uint32(strings.Index(model, "keep")) {
						t.Fatalf("definition %v", hits)
					}
				case 5, 6:
					if len(hits) != 0 {
						t.Fatalf("stale after edit on %d: %v", m.ID, hits)
					}
				}
			}
			if fmt.Sprint(order) != "[1 3 10 4 2 8 9 5 6 7]" {
				t.Fatalf("response order %v", order)
			}
			for _, i := range []int{2, 3, 4, 5, 6, 8, 9, 10} {
				if completed[i] != 1 {
					t.Fatalf("id %d completed %d times", i, completed[i])
				}
			}
		})
	}
}

func TestInterleavedScriptReadBarriers(t *testing.T) {
	const file = "file:///sample/main.ts"
	s := session{workspace: workspace{open: map[string]document{file: {URI: file}}}}
	ask := func(uri string, method string) incoming {
		p, err := json.Marshal(obj{"textDocument": obj{"uri": uri}})
		if err != nil {
			t.Fatal(err)
		}
		return incoming{req: request{ID: json.RawMessage("1"), Method: method, Params: p}}
	}
	def := ask(file, "textDocument/definition")
	for _, barrier := range []incoming{
		{err: io.EOF}, {invalid: true},
		ask(file, "textDocument/didChange"), ask(file, "textDocument/rename"),
		ask(file, "shutdown"), ask(file, "textDocument/references"),
		ask("file:///sample/unopened.ts", "textDocument/definition"),
		ask("file:///sample/view.java", "textDocument/definition"),
	} {
		frames := make(chan incoming, 2)
		frames <- barrier
		frames <- def
		inbox := interactiveReads{messages: frames, remaining: 2}
		for range 2 {
			if _, ok := inbox.next(&s); ok || inbox.pending == nil || len(frames) != 1 {
				t.Fatalf("skipped barrier %v", barrier.req.Method)
			}
		}
	}
	frames := make(chan incoming, 2)
	frames <- def
	frames <- def
	inbox := interactiveReads{messages: frames, remaining: 1}
	if _, ok := inbox.next(&s); !ok {
		t.Fatal("no definition")
	}
	if _, ok := inbox.next(&s); ok || len(frames) != 1 {
		t.Fatal("exceeded turn budget")
	}
}

func TestInterleavedScriptQueueLimitAndBarriers(t *testing.T) {
	const file = "file:///main.ts"
	s := session{workspace: workspace{open: map[string]document{file: {URI: file}}}}
	ref := func(id int) incoming {
		return incoming{req: request{ID: json.RawMessage(fmt.Sprint(id)), Method: "textDocument/references", Params: json.RawMessage(`{"textDocument":{"uri":"file:///main.ts"},"position":{"line":0,"character":1}}`)}}
	}
	def := ref(11)
	def.req.Method = "textDocument/definition"
	for _, test := range []struct {
		last incoming
		size int
	}{
		{ref(21), maxDeferredReferences},
		{incoming{req: request{Method: "textDocument/didChange"}}, 1},
		{incoming{err: io.EOF}, 2},
		{incoming{invalid: true}, 3},
	} {
		ch := make(chan incoming, test.size+2)
		for i := range test.size {
			ch <- ref(i + 1)
		}
		ch <- test.last
		ch <- def
		q := interactiveReads{messages: ch, remaining: maxInterleavedDefinitions}
		if _, ok := q.next(&s); ok || q.pending == nil || len(ch) != 1 {
			t.Fatal("crossed barrier or exceeded queue limit")
		}
		for i := range test.size {
			got, ok := q.queued()
			if !ok || string(got.req.ID) != fmt.Sprint(i+1) {
				t.Fatal("lost FIFO ordering")
			}
			if _, hit := q.next(&s); hit {
				t.Fatal("skipped pending barrier")
			}
		}
		got, ok := q.queued()
		if !ok || got.err != test.last.err || got.invalid != test.last.invalid || got.req.Method != test.last.req.Method || string(got.req.ID) != string(test.last.req.ID) {
			t.Fatal("lost barrier")
		}
		if _, ok := q.queued(); ok {
			t.Fatal("extra queued read")
		}
	}
}

func TestShortScriptReadsHaveBoundedPriority(t *testing.T) {
	const file = "file:///app.ts"
	const text = "api.common(); api.rare(); api.Ω();"
	m := newManifest(onDemand)
	for i := 0; i < tsFileLimit+2; i++ {
		m.rememberTSWords(fmt.Sprintf("f%d.ts", i), []byte("api.common()"))
	}
	s := session{workspace: workspace{manifest: m, open: map[string]document{file: {URI: file, Text: text}}}}
	requestAt := func(id int, ch uint32) incoming {
		p, err := json.Marshal(obj{"textDocument": obj{"uri": file}, "position": protocol.Position{Character: ch}})
		if err != nil {
			t.Fatal(err)
		}
		return incoming{req: request{Method: "textDocument/references", ID: json.RawMessage(fmt.Sprint(id)), Params: p}}
	}
	rare := uint32(strings.Index(text, "rare"))
	omega := uint32(strings.Index(text, "Ω"))
	q := interactiveReads{references: []incoming{
		requestAt(1, 5), requestAt(2, rare), requestAt(3, omega), requestAt(4, rare), requestAt(5, rare), requestAt(6, 200),
	}}
	var order []string
	note := func(f incoming) { order = append(order, string(f.req.ID)) }
	q.yieldShortReads(&s, "common", func(f incoming) {
		note(f)
		q.yieldShortReads(&s, "common", func(incoming) { t.Fatal("recursive fallback") })
	})
	if fmt.Sprint(order) != "[2 4]" {
		t.Fatalf("short reads %v", order)
	}
	for f, ok := q.queued(); ok; f, ok = q.queued() {
		note(f)
	}
	if fmt.Sprint(order) != "[2 4 1 3 5 6]" {
		t.Fatalf("queue order %v", order)
	}
}

func TestScriptReadAheadLimit(t *testing.T) {
	var frames bytes.Buffer
	for _, text := range []string{"small", strings.Repeat("a", maxDeferredFrameSize), "last"} {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"text":%q}}`, text)
		fmt.Fprintf(&frames, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	for _, cancelLarge := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		messages := make(chan incoming, maxDeferredReferences)
		done := make(chan struct{})
		go func() {
			defer close(done)
			readRequests(ctx, bytes.NewReader(frames.Bytes()), messages, nil, false)
		}()
		small, large := <-messages, <-messages
		if small.taken != nil || large.taken == nil || len(messages) > 0 {
			cancel()
			t.Fatal("unexpected read-ahead past a large frame")
		}
		if cancelLarge {
			cancel()
		} else {
			close(large.taken)
			if (<-messages).taken != nil || (<-messages).err != io.EOF {
				cancel()
				t.Fatal("reader failed to resume")
			}
		}
		<-done
		cancel()
		if len(messages) > 0 {
			t.Fatal("read another frame past cancellation")
		}
	}
}
