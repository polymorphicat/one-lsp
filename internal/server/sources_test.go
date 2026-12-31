package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/deps"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

// Test the real frame loop with a controlled, offline download. In
// particular, the definition response must not block edits or other RPCs.
type importClient struct {
	t        *testing.T
	conn     net.Conn
	reader   *bufio.Reader
	dir, uri string
	started  chan deps.SourceRequest
	finish   chan error
	stopped  chan struct{}
}

func newImportClient(t *testing.T, withBinary bool, groups ...string) *importClient {
	t.Helper()
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("MAVEN_REPO_LOCAL", t.TempDir())
	t.Setenv("GRADLE_USER_HOME", t.TempDir())
	t.Setenv("ONE_LSP_CACHE", cache)
	for file, data := range map[string]string{
		"build.gradle.kts": `dependencies { implementation("demo:lib:1") }`,
		"Use.kt":           "import demo.Parent as P\nval p = P()\n",
		"Use.java":         "import demo.Parent;\nclass Use { Parent p; }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	client, server := net.Pipe()
	c := &importClient{t: t, conn: client, reader: bufio.NewReader(client), dir: filepath.Join(cache, "demo/lib/1"),
		uri: fileURI(filepath.Join(root, "Use.kt")), started: make(chan deps.SourceRequest, 4), finish: make(chan error, 1), stopped: make(chan struct{}, 4)}
	if withBinary {
		c.publishBinary()
	}
	if err := client.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		done <- Run(context.Background(), server, server, Options{fetch: func(ctx context.Context, a deps.SourceRequest) error {
			c.started <- a
			select {
			case <-ctx.Done():
				c.stopped <- struct{}{}
				return ctx.Err()
			case err := <-c.finish:
				return err
			}
		}})
	}()
	t.Cleanup(func() {
		defer client.Close()
		if !t.Failed() {
			c.send(992, "shutdown", nil)
			c.read(992)
			c.send(0, "exit", nil)
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	})
	c.send(1, "initialize", map[string]any{"rootUri": fileURI(root), "initializationOptions": map[string]any{"disableIndexCache": true, "sourceDownloadGroups": groups}})
	c.read(1)
	return c
}
func (c *importClient) publishBinary() {
	testjar.Write(c.t, filepath.Join(c.dir, "lib-1.jar"), map[string][]byte{"demo/Parent.class": testjar.Class("demo/Parent", "java/lang/Object")})
}
func (c *importClient) send(id int, method string, p any) {
	c.t.Helper()
	msg := map[string]any{"method": method, "params": p}
	if id != 0 {
		msg["id"] = id
	}
	data, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := fmt.Fprintf(c.conn, "Content-Length: %d\r\n\r\n%s", len(data), data); err != nil {
		c.t.Fatal(err)
	}
}
func (c *importClient) read(id int) json.RawMessage {
	c.t.Helper()
	body, err := readMessage(c.reader)
	if err != nil {
		c.t.Fatal(err)
	}
	var response struct {
		ID     int
		Result json.RawMessage
		Error  *rpcError
	}
	if json.Unmarshal(body, &response) != nil || response.ID != id {
		c.t.Fatalf("expected %d, got %s", id, body)
	}
	if response.Error != nil {
		if response.Error.Code != -32800 {
			c.t.Fatal(string(body))
		}
		return nil
	}
	return response.Result
}
func (c *importClient) point(line, character uint32) params {
	return params{Document: document{URI: c.uri}, Position: protocol.Position{Line: line, Character: character}}
}
func (c *importClient) await() {
	c.t.Helper()
	select {
	case a := <-c.started:
		if a.String() != "demo:lib:1" {
			c.t.Fatal(a)
		}
	case <-time.After(3 * time.Second):
		c.t.Fatal("missing source request")
	}
}

func TestSourceOnDefinition(t *testing.T) {
	for _, binary := range []bool{true, false} {
		t.Run(fmt.Sprintf("binary=%t", binary), func(t *testing.T) {
			c := newImportClient(t, binary, "demo")
			c.send(2, "textDocument/hover", c.point(0, 9))
			c.read(2)
			c.send(3, "textDocument/definition", c.point(1, 8))
			c.read(3)
			if len(c.started) != 0 {
				t.Fatal("downloaded on hover or usage")
			}
			c.send(4, "textDocument/definition", c.point(0, 8))
			c.await()
			c.send(5, "textDocument/definition", c.point(0, 22))
			c.send(6, "oneLsp/status", nil)
			c.read(6)
			if !binary {
				c.publishBinary()
			}
			const src = "package demo;\npublic class Parent {}\n"
			testjar.Write(t, filepath.Join(c.dir, "lib-1-sources.jar"), map[string][]byte{"demo/Parent.java": []byte(src)})
			c.finish <- nil
			var hits []protocol.Location
			if err := json.Unmarshal(c.read(4), &hits); err != nil || len(hits) != 1 || !strings.HasPrefix(hits[0].URI, "one-lsp:/sources/") || hits[0].Range.Start.Line != 1 {
				t.Fatal(hits, err)
			}
			if got := string(c.read(5)); !strings.Contains(got, hits[0].URI) {
				t.Fatal(got)
			}
			c.send(7, "oneLsp/readClass", map[string]any{"uri": hits[0].URI})
			var body string
			if json.Unmarshal(c.read(7), &body) != nil || body != src {
				t.Fatal(body)
			}
			c.uri = strings.TrimSuffix(c.uri, ".kt") + ".java"
			c.send(8, "textDocument/definition", c.point(0, 8))
			if got := string(c.read(8)); !strings.Contains(got, hits[0].URI) || len(c.started) != 0 {
				t.Fatal("source was not reused", got)
			}
		})
	}
}

func TestSourceFailureAndPolicy(t *testing.T) {
	for _, group := range []string{"", "not.demo", "demo"} {
		t.Run(group, func(t *testing.T) {
			var groups []string
			if group != "" {
				groups = []string{group}
			}
			c := newImportClient(t, true, groups...)
			for i := 2; i < 4; i++ {
				c.send(i, "textDocument/definition", c.point(0, 13))
				if group == "demo" && i == 2 {
					c.await()
					c.finish <- errors.New("offline")
				}
				if got := string(c.read(i)); !strings.Contains(got, "/demo/Parent.java") || strings.Contains(got, "/sources/") {
					t.Fatal(got)
				}
			}
			if len(c.started) > 0 {
				t.Fatal("unexpected download")
			}
		})
	}
}

func TestSourceCancelAndEdit(t *testing.T) {
	c := newImportClient(t, true, "demo")
	c.send(2, "textDocument/definition", c.point(0, 9))
	c.await()
	c.send(3, "textDocument/definition", c.point(0, 9))
	for _, id := range []int{2, 3} {
		c.send(0, "$/cancelRequest", map[string]int{"id": id})
		if c.read(id) != nil {
			t.Fatal("expected cancellation", id)
		}
		if id == 2 && len(c.stopped) != 0 {
			t.Fatal("cancelled shared download")
		}
	}
	select {
	case <-c.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("abandoned transfer still running")
	}
	c.send(4, "textDocument/definition", c.point(0, 9))
	c.await()
	c.send(0, "textDocument/didOpen", map[string]any{"textDocument": document{URI: c.uri, Version: 2, Text: "import demo.Other\n"}})
	c.send(5, "oneLsp/status", nil)
	c.read(5)
	c.finish <- nil
	if got := string(c.read(4)); got != "[]" {
		t.Fatal("stale location", got)
	}
}
