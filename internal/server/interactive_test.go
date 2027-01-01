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
			send(3, "textDocument/definition", target)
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
				case 2:
					if len(hits) != 1 || hits[0].URI != caller || hits[0].Range.Start.Line != 1 {
						t.Fatalf("pre-edit references %v", hits)
					}
				case 3:
					if len(hits) != 1 || hits[0].URI != uri || hits[0].Range.Start.Character != uint32(strings.Index(model, "keep")) {
						t.Fatalf("definition %v", hits)
					}
				case 5, 6:
					if len(hits) != 0 {
						t.Fatalf("stale after edit on %d: %v", m.ID, hits)
					}
				}
			}
			if fmt.Sprint(order) != "[1 3 4 2 5 6 7]" {
				t.Fatalf("response order %v", order)
			}
			for i := 2; i <= 6; i++ {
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
