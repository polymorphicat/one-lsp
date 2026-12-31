package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSession(t *testing.T) {
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	root := t.TempDir()
	for name, src := range map[string]string{
		"src/Java.java":             "package demo; class Java { static String hello() { return \"hello\"; } }",
		"src/调用.kt":                 "package demo\nfun call() = Java.hello()\n",
		"build/generated/Java.java": "package demo; class Java { static void hello(){} }",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var input, output bytes.Buffer
	send := func(msg string) {
		fmt.Fprintf(&input, "Content-Length: %d\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n%s", len(msg), msg)
	}
	send(`{"jsonrpc":"2.0","id":0,"method":"workspace/symbol"}`)
	send(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"workspaceFolders":[{"uri":%q}]}}`, fileURI(root)))
	send(`{"jsonrpc":"2.0","method":"initialized","params":{}}`)
	uri := fileURI(filepath.Join(root, "src", "调用.kt"))
	send(fmt.Sprintf(`{"jsonrpc":"2.0","id":"definition","method":"textDocument/definition","params":{"textDocument":{"uri":%q},"position":{"line":1,"character":19}}}`, uri))
	send(`{"jsonrpc":"2.0","id":3,"method":"workspace/symbol","params":{"query":"hello"}}`)
	send(`{"jsonrpc":"2.0","id":4,"method":"unknown"}`)
	send(`{"jsonrpc":"2.0","id":5,"method":"shutdown"}`)
	send(`{"jsonrpc":"2.0","method":"exit"}`)
	if err := Serve(&input, &output); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(&output)
	for i, expected := range []string{`"code":-32002`, `"definitionProvider":true`, `"id":"definition"`, `"name":"hello"`, `"code":-32601`, `"result":null`} {
		data, err := readMessage(reader)
		if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte(expected)) {
			t.Fatalf("want %s, got %s, %v", expected, data, err)
		}
		if i == 2 || i == 3 {
			if bytes.Count(data, []byte("Java.java")) != 1 || bytes.Contains(data, []byte("generated")) {
				t.Fatalf("expected only source file: %s", data)
			}
		}
	}
	if _, err := readMessage(reader); err != io.EOF {
		t.Fatalf("unexpected extra response: %v", err)
	}
}

func TestInvalidFrame(t *testing.T) {
	for _, frame := range []string{"Content-Length: -1\r\n\r\n", "Content-Length: 4\r\n\r\n{}", "Content-Length: 999999999\r\n\r\n", "X: 2\r\n\r\n{}"} {
		if _, err := readMessage(bufio.NewReader(strings.NewReader(frame))); err == nil {
			t.Errorf("accepted %q", frame)
		}
	}
}
