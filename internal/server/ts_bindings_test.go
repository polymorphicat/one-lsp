package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTSProjectBindingsStayFileLocal(t *testing.T) {
	root, query := tsProjectFixture(t, tsProjectMinCallers)
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	const stored = "export const value=1; value;"
	const changed = "export const other=1; other;"
	path := filepath.Join(root, "late.ts")
	if err := os.WriteFile(path, []byte(stored), 0600); err != nil {
		t.Fatal(err)
	}
	uri := fileURI(path)
	owner := tsSession(t, root)
	owner.changeDocument("textDocument/didOpen", query)
	checkProjectCallers(t, owner, query, tsProjectMinCallers)
	p := owner.manifest.tsProject
	if p == nil || !p.program.Matches(filepath.ToSlash(path), stored) {
		t.Fatal("missing project input")
	}
	// The first scan may use a checked tree. Share only its compact bindings.
	owner.openCache()
	load := func(s *session, text string) {
		t.Helper()
		data := []byte(text)
		state, err := s.indexDisk(uri, data, fileKey(path, data))
		if err != nil || state != protocol.Parsed {
			t.Fatalf("index: %s, %v", state, err)
		}
	}
	check := func(s *session, text, name string) {
		t.Helper()
		at := protocol.Position{Character: uint32(strings.LastIndex(text, name))}
		if got := s.syntax.LookupName(path, at); got != name {
			t.Errorf("got %q, want %q", got, name)
		}
	}
	load(owner, stored)
	owner.cache.Flush()
	check(owner, stored, "value")
	peer := tsSession(t, root)
	peer.pool = owner.pool
	load(peer, stored)
	if peer.reused != 1 {
		t.Fatal("did not share the disk scan")
	}
	// Same name on disk, same byte count, different source. The compiler
	// still holds the first revision while the disk scan changes.
	load(owner, changed)
	check(owner, changed, "other")
	check(peer, stored, "value")
	owner.manifest.releaseTSProject()
	check(peer, stored, "value")
	owner.cache.Flush()
	restarted := tsSession(t, root)
	restarted.openCache()
	load(restarted, stored)
	if restarted.cache.Stats().Files.Hits != 1 {
		t.Fatal("no SQLite restore")
	}
	check(restarted, stored, "value")
}
