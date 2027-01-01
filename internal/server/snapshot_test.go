package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type obj = map[string]any

func snapshotRequest(t *testing.T, s *snapshot, method string, params obj, want int) any {
	t.Helper()
	p, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	res, failure := s.dispatch(context.Background(), request{Method: method, Params: p})
	if (failure == nil && want != 0) || (failure != nil && failure.Code != want) {
		t.Fatalf("%s %v: got %v %v, want code %d", method, params, res, failure, want)
	}
	return res
}
func createSnapshot(t *testing.T, files map[string]string) (*snapshot, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "修订 1")
	for name, src := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := &snapshot{}
	snapshotRequest(t, s, "textDocument/definition", nil, -32002)
	snapshotRequest(t, s, "initialize", obj{"rootUri": fileURI(root)}, 0)
	t.Cleanup(s.release)
	snapshotRequest(t, s, "textDocument/definition", nil, -32002)
	snapshotRequest(t, s, "initialized", nil, 0)
	return s, root
}

func snapshotQuery(uri string, line, character int) obj {
	return obj{"textDocument": obj{"uri": uri}, "position": obj{"line": line, "character": character}}
}

func TestSnapshotOverlay(t *testing.T) {
	const orig = "export function f(){}"
	s, root := createSnapshot(t, map[string]string{"a.ts": orig, "b.ts": "import { f } from './a'\nf()"})
	a, b := s.uri("a.ts"), s.uri("b.ts")
	snapshotRequest(t, s, "initialize", obj{"rootUri": fileURI(t.TempDir())}, -32600)
	defer func() {
		data, err := os.ReadFile(filepath.Join(root, "a.ts"))
		if err != nil || string(data) != orig {
			t.Fatal("disk changed", string(data), err)
		}
		if _, err := os.Stat(filepath.Join(root, "mem.ts")); !os.IsNotExist(err) {
			t.Fatal("virtual file was created", err)
		}
	}()
	assert := func(uri string, line int) {
		t.Helper()
		loc := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(uri, 1, 0), 0).([]protocol.Location)
		if line < 0 && len(loc) == 0 {
			return
		}
		if len(loc) != 1 || loc[0].URI != a || int(loc[0].Range.Start.Line) != line {
			t.Fatalf("line %d: %+v", line, loc)
		}
	}
	assert(b, 0)
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": a, "version": 1, "text": "\n" + orig}}, 0)
	assert(b, 1)
	for _, ver := range []int{3, 2} {
		snapshotRequest(t, s, "textDocument/didChange", obj{"textDocument": obj{"uri": a, "version": ver}, "contentChanges": []obj{{"text": fmt.Sprintf("%s%s", bytes.Repeat([]byte("\n"), ver), orig)}}}, 0)
		assert(b, 3)
	}
	snapshotRequest(t, s, "textDocument/didClose", snapshotQuery(a, 0, 0), 0)
	assert(b, 0)
	mem := s.uri("mem.ts")
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": mem, "version": 1, "text": "import { f } from './a'\nf()"}}, 0)
	assert(mem, 0)
	snapshotRequest(t, s, "textDocument/didClose", snapshotQuery(mem, 0, 0), 0)
	assert(mem, -1)
	snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri("a.unknown"), 0, 0), -32004)
	snapshotRequest(t, s, "shutdown", nil, 0)
	snapshotRequest(t, s, "textDocument/definition", snapshotQuery(b, 1, 0), -32600)
}

func TestSnapshotBoundaries(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "v1")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "v2")
	for path, text := range map[string]string{
		filepath.Join(outside, "a.ts"):       "export function f(){}",
		filepath.Join(root, "build", "a.ts"): "export function f(){}",
		filepath.Join(root, "b.ts"):          "import { f } from './a'\nf()",
		filepath.Join(root, "c.ts"):          "import { f } from './other/a'\nf()",
		filepath.Join(root, "d.ts"):          "import { f } from './build/a'\nf()",
		filepath.Join(root, "e.ts"):          "import { f } from '../v2/a'\nf()",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0400); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"a.ts": filepath.Join(outside, "a.ts"), "other": outside} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skip(err)
		}
	}
	s := &snapshot{}
	for _, invalid := range []obj{
		{"rootUri": "https://example.org/src"},
		{"rootUri": fileURI(root), "workspaceFolders": []obj{{"uri": fileURI(outside)}}},
		{"rootUri": fileURI(filepath.Join(root, "other"))},
		{"workspaceFolders": []obj{{"uri": fileURI(root)}, {"uri": fileURI(outside)}}},
	} {
		snapshotRequest(t, s, "initialize", invalid, -32602)
	}
	snapshotRequest(t, s, "initialize", obj{"rootUri": fileURI(root)}, 0)
	defer s.handle.Close()
	snapshotRequest(t, s, "initialized", nil, 0)
	for _, uri := range []string{fileURI(outside) + "/a.ts", fileURI(root) + "/%2e%2e/v2/a.ts", "file://remote/a.ts", s.uri("build/a.ts"), s.uri(".git/test.ts"), s.uri("a.ts") + "?X=1"} {
		for _, m := range []string{"textDocument/didOpen", "textDocument/definition", "textDocument/references", "textDocument/declaration", "textDocument/typeDefinition", "textDocument/implementation"} {
			snapshotRequest(t, s, m, snapshotQuery(uri, 0, 0), -32602)
		}
	}
	for _, rel := range []string{"b.ts", "c.ts", "d.ts", "e.ts"} {
		v := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri(rel), 1, 0), 0)
		raw, _ := json.Marshal(v)
		if string(raw) != "[]" {
			t.Fatalf("unexpected result from %s: %s", rel, raw)
		}
	}
}

func TestSnapshotLanguages(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	pkg := filepath.Join(cache, "example.org", "outside@v1.0.0")
	if err := os.MkdirAll(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "a.go"), []byte("package outside\nfunc Other(){}"), 0600); err != nil {
		t.Fatal(err)
	}
	s, _ := createSnapshot(t, map[string]string{
		"go.mod":   "module example.org/project\nrequire example.org/outside v1.0.0\n",
		"lib/a.go": "package lib\nfunc Hello(){}",
		"b.go":     "package main\nimport \"example.org/project/lib\"\nimport \"example.org/outside\"\nfunc main(){\nlib.Hello()\noutside.Other()\n}",
		"A.java":   "package demo; class A { static String hello() { return \"hello\"; } }",
		"B.kt":     "package demo\nfun call() = A.hello()\n",
	})
	for _, q := range []struct {
		from      string
		line, col int
		to        string
	}{
		{"b.go", 4, 5, "lib/a.go"}, {"b.go", 5, 9, ""}, {"B.kt", 1, 16, "A.java"},
	} {
		got := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri(q.from), q.line, q.col), 0).([]protocol.Location)
		if q.to == "" && len(got) == 0 {
			continue
		}
		if len(got) != 1 || got[0].URI != s.uri(q.to) {
			t.Errorf("%+v -> %+v", q, got)
		}
	}
}

func TestSnapshotCancellationAndDeadline(t *testing.T) {
	for _, code := range []int{-32800, -32001} {
		var out bytes.Buffer
		r := responses{out: &out, active: map[string]*snapshotJob{}}
		j := &snapshotJob{req: request{ID: json.RawMessage(`"q"`)}}
		timeout := time.Minute
		if code == -32001 {
			timeout = time.Nanosecond
		}
		if err := r.register(j, timeout); err != nil {
			t.Fatal(err)
		}
		if code == -32800 {
			r.cancel(json.RawMessage(`{"id":"q"}`))
		}
		select {
		case <-j.ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("not cancelled")
		}
		r.finish(j, []int{1}, nil)
		r.finish(j, nil, nil)
		data, err := readMessage(bufio.NewReader(&out))
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			ID    string
			Error rpcError
		}
		if json.Unmarshal(data, &v) != nil || v.ID != "q" || v.Error.Code != code || bytes.Contains(data, []byte("result")) {
			t.Fatal(string(data))
		}
	}
}
