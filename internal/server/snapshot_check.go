package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// CheckSnapshotCommand uses the installed executable over actual pipes. The two servers
// coexist, with identical relative paths but distinct roots and coordinates.
func CheckSnapshotCommand(ctx context.Context, exe string) error {
	dir, err := os.MkdirTemp("", "one-lsp snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	var clients [2]snapshotCheckClient
	for i := range clients {
		c := &clients[i]
		root := filepath.Join(dir, fmt.Sprintf("V%d", i+1))
		if err := os.Mkdir(root, 0700); err != nil {
			return err
		}
		const a = "export function greet(name: string) { return name }\n"
		if err := os.WriteFile(filepath.Join(root, "a.ts"), []byte(strings.Repeat("// V2\n", i)+a), 0600); err != nil {
			return err
		}
		// Only the editor overlay contains the use, not the disk version.
		if err := os.WriteFile(filepath.Join(root, "b.ts"), []byte("// base\n"), 0600); err != nil {
			return err
		}
		c.root = root
		child, stop := context.WithCancel(ctx)
		defer stop()
		cmd := exec.CommandContext(child, exe, "--stdio", "--snapshot")
		cmd.Stderr = os.Stderr
		c.in, err = cmd.StdinPipe()
		if err != nil {
			return err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		c.out = bufio.NewReader(out)
		if err := cmd.Start(); err != nil {
			return err
		}
		c.cmd = cmd
		defer func() {
			stop()
			if cmd.ProcessState == nil {
				cmd.Wait()
			}
		}()
	}
	for i := range clients {
		if err := clients[i].check(uint32(i)); err != nil {
			return fmt.Errorf("V%d: %w", i+1, err)
		}
	}
	for i := range clients {
		c := &clients[i]
		if err := c.call(5, "shutdown", nil, nil); err != nil {
			return err
		}
		if err := c.call(0, "exit", nil, nil); err != nil {
			return err
		}
		if err := c.cmd.Wait(); err != nil {
			return err
		}
	}
	return nil
}

type snapshotCheckClient struct {
	root string
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
}

func (c *snapshotCheckClient) call(id int, method string, params, dst any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != 0 {
		msg["id"] = id
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(c.in, "Content-Length: %d\r\n\r\n%s", len(data), data); err != nil || id == 0 {
		return err
	}
	resp, err := readMessage(c.out)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	var v struct {
		ID      int
		JSONRPC string
		Result  json.RawMessage
	}
	if err := json.Unmarshal(resp, &v); err != nil || v.ID != id || v.JSONRPC != "2.0" || v.Result == nil {
		return fmt.Errorf("unexpected %s response: %s", method, resp)
	}
	if dst != nil {
		return json.Unmarshal(v.Result, dst)
	}
	return nil
}

func (c *snapshotCheckClient) check(line uint32) error {
	init := map[string]any{"rootUri": fileURI(c.root), "processId": os.Getpid(), "capabilities": map[string]any{}}
	if err := c.call(1, "initialize", init, nil); err != nil {
		return err
	}
	if err := c.call(0, "initialized", map[string]any{}, nil); err != nil {
		return err
	}
	b := fileURI(filepath.Join(c.root, "b.ts"))
	const source = "import { greet } from \"./a\";\nconst icon = \"😀\"; greet(\"demo\");\n"
	doc := map[string]any{"uri": b, "languageId": "typescript", "version": 1, "text": source}
	if err := c.call(0, "textDocument/didOpen", map[string]any{"textDocument": doc}, nil); err != nil {
		return err
	}
	pos := protocol.Position{Line: 1, Character: 19} // 😀 occupies two UTF-16 units.
	query := map[string]any{"textDocument": map[string]any{"uri": b}, "position": pos}
	var defs []protocol.Location
	if err := c.call(2, "textDocument/definition", query, &defs); err != nil {
		return err
	}
	want := protocol.Location{URI: fileURI(filepath.Join(c.root, "a.ts")), Range: protocol.Range{
		Start: protocol.Position{Line: line, Character: 16}, End: protocol.Position{Line: line, Character: 21},
	}}
	if len(defs) != 1 || defs[0] != want {
		return fmt.Errorf("definition %v, want %v", defs, want)
	}
	use := protocol.Location{URI: b, Range: protocol.Range{Start: pos, End: protocol.Position{Line: 1, Character: 24}}}
	for i, include := range []bool{false, true} {
		query["context"] = map[string]bool{"includeDeclaration": include}
		var refs []protocol.Location
		if err := c.call(3+i, "textDocument/references", query, &refs); err != nil {
			return err
		}
		if !slices.Contains(refs, use) || slices.Contains(refs, want) != include {
			return fmt.Errorf("references with includeDeclaration=%t: %v", include, refs)
		}
		for _, ref := range refs {
			if ref.URI != b && ref != want {
				return fmt.Errorf("unexpected reference %v", ref)
			}
		}
	}
	return nil
}
