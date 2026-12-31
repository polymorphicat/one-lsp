package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestCompilationDatabaseScopeAndLifetime(t *testing.T) {
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	root := t.TempDir()
	uri := func(name string) string { return fileURI(filepath.Join(root, name)) }
	const on = `[{"file":"main.c","directory":".","arguments":["cc","-DENABLE","-c","main.c"]}]`
	const off = `[{"file":"main.c","directory":".","command":"cc -U ENABLE -c main.c"}]`
	const header = "#ifdef ENABLE\n#define SELECTED 1\n#else\n#define SELECTED 2\n#endif\n"
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.c", "#include \"api.h\"\nint v = SELECTED;\n")
	write("api.h", header)
	write(compileCommands, on)
	var pool Pool
	open := func(lang string) *session {
		t.Helper()
		s := &session{workspace: *memoryWorkspace(&pool)}
		t.Cleanup(s.close)
		var p params
		p.RootURI = fileURI(root)
		p.Options.Languages = []string{lang}
		p.Options.IndexMode = "preload"
		p.Options.FallbackFlags = []string{"-UENABLE"}
		if _, err := s.initialize(p); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := open("c"), open("c")
	headerURI, configURI := uri("api.h"), uri(compileCommands)
	config := params{Document: document{URI: configURI, Version: 1, Text: off}}
	check := func(s *session, line uint32) {
		t.Helper()
		hits := s.syntax.Definition(uri("main.c"), protocol.Position{Line: 1, Character: 10})
		if len(hits) != 1 || hits[0].URI != headerURI || hits[0].Range.Start.Line != line {
			t.Fatalf("line %d: %v", line, hits)
		}
	}
	check(a, 1)
	check(b, 1)
	if a.syntax.DiskFile(headerURI) != b.syntax.DiskFile(headerURI) {
		t.Fatal("matching profiles did not share a header")
	}
	a.changeDocument("textDocument/didOpen", config)
	check(a, 3)
	check(b, 1)
	if a.syntax.DiskFile(headerURI) == b.syntax.DiskFile(headerURI) {
		t.Fatal("opposite profiles shared syntax")
	}
	a.changeDocument("textDocument/didOpen", params{Document: document{URI: headerURI, Version: 1, Text: "\n" + header}})
	check(a, 4)
	a.watchedFile(configURI, false)
	check(a, 4)
	a.changeDocument("textDocument/didClose", config)
	check(a, 2)
	check(b, 1)
	write(compileCommands, off)
	b.watchedFile(configURI, false)
	check(a, 2)
	check(b, 3)
	a.watchedFile(configURI, false)
	check(a, 4)
	a.changeDocument("textDocument/didClose", params{Document: document{URI: headerURI}})
	check(a, 3)
	a.close()
	check(b, 3)
	b.close()
	if len(pool.files) != 0 {
		t.Fatalf("retained %d files", len(pool.files))
	}
	c := open("c")
	check(c, 3)
	if stats := c.cache.Stats(); stats.Files.Hits != 2 || stats.Writes != 0 {
		t.Fatalf("cold reparse for matching profile: %+v", stats)
	}
	c.close()
	write(compileCommands, on)
	d := open("c")
	check(d, 1)
	if stats := d.cache.Stats(); stats.Files.Hits != 2 || stats.Writes != 0 {
		t.Fatalf("other profile vanished: %+v", stats)
	}
	d.close()
	disabled := open("go")
	if disabled.syntax.CompilationUsage().Files != 0 || disabled.syncs(filepath.Join(root, compileCommands)) {
		t.Fatal("C/C++ disabled but build input read")
	}
}

func TestCompilationInputBoundaries(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	w := &workspace{roots: []string{root}, languages: []string{"cpp"}}
	if err := os.WriteFile(filepath.Join(external, compileCommands), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(root, "build")); err != nil {
		t.Skip(err)
	}
	if _, data := w.commandInput(root); data != nil {
		t.Fatal("followed external build symlink")
	}
	if err := os.Symlink(filepath.Join(external, compileCommands), filepath.Join(root, compileCommands)); err != nil {
		t.Fatal(err)
	}
	if _, data := w.commandInput(root); data == nil || len(data) > 0 {
		t.Fatal("followed symlink or accepted lower-priority input")
	}
	for _, dir := range []string{external, filepath.Join(root, "other"), filepath.Join(root, "nested", "build")} {
		if w.syncs(filepath.Join(dir, compileCommands)) {
			t.Fatalf("unexpected compiler input in %s", dir)
		}
	}
}

// A checkout can contain an untracked build database from another branch.
// Only the client's declared, verified version is allowed to control it.
func TestPinnedCompilationDatabase(t *testing.T) {
	root := t.TempDir()
	ids := blobManifest{}
	for name, body := range map[string]string{
		"main.c":        "#include \"api.h\"\nint v = SELECTED;\n",
		"api.h":         "#ifdef ENABLE\n#define SELECTED 1\n#else\n#define SELECTED 2\n#endif\n",
		compileCommands: `[{"file":"main.c","command":"cc -DENABLE -c main.c"}]`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		ids[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(body), body))))
	}
	open := func(want int) *snapshot {
		t.Helper()
		s := &snapshot{}
		snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{
			"snapshotRootUri": fileURI(root), "gitBlobs": ids, "indexMode": onDemand, "fallbackFlags": []string{"-UENABLE"},
		}}, want)
		if want == 0 {
			t.Cleanup(func() { s.handle.Close() })
			snapshotRequest(t, s, "initialized", nil, 0)
		}
		return s
	}
	check := func(s *snapshot, line uint32) {
		t.Helper()
		result := snapshotRequest(t, s, "textDocument/definition", snapshotQuery(s.uri("main.c"), 1, 10), 0).([]protocol.Location)
		if len(result) != 1 || result[0].URI != s.uri("api.h") || result[0].Range.Start.Line != line {
			t.Fatalf("want line %d, got %v", line, result)
		}
	}
	pinned := open(0)
	check(pinned, 1)
	snapshotRequest(t, pinned, "textDocument/didOpen", obj{"textDocument": obj{"uri": pinned.uri(compileCommands), "version": 1, "text": "[]"}}, -32602)
	original := ids[compileCommands]
	delete(ids, compileCommands)
	check(open(0), 3)
	ids[compileCommands] = original
	if err := os.WriteFile(filepath.Join(root, compileCommands), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	open(-32003)
	check(pinned, 1)
}
