package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestNativeFlagsIsolateSessionsAndCache(t *testing.T) {
	t.Setenv("ONE_LSP_INDEX_CACHE", t.TempDir())
	root := t.TempDir()
	const code = "#include \"api.h\"\nint v = SELECTED;\n"
	const header = "#ifdef ENABLE\n#define SELECTED 1\n#else\n#define SELECTED 2\n#endif\n"
	uri := func(name string) string { return fileURI(filepath.Join(root, name)) }
	for name, text := range map[string]string{"api.h": header, "main.c": code} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var p Pool
	var init params
	init.RootURI = fileURI(root)
	init.Options.Languages = []string{"c"}
	init.Options.IndexMode = "preload"
	check := func(idx *lexical.Index, line uint32) {
		t.Helper()
		d := idx.Definition(uri("main.c"), protocol.Position{Line: 1, Character: 10})
		if len(d) != 1 || d[0].URI != uri("api.h") || d[0].Range.Start.Line != line {
			t.Fatalf("got %v want line %d", d, line)
		}
	}
	window := func(flag string, line uint32) *session {
		t.Helper()
		s := &session{workspace: *memoryWorkspace(&p)}
		t.Cleanup(s.close)
		init.Options.FallbackFlags = []string{flag}
		if _, failure := s.initialize(init); failure != nil {
			t.Fatal(failure)
		}
		check(s.syntax, line)
		return s
	}
	a := window("-DENABLE", 1)
	b := window("-UENABLE", 3)
	c := window("-DENABLE", 1)
	file := uri("api.h")
	if a.syntax.DiskFile(file) == b.syntax.DiskFile(file) || a.syntax.DiskFile(file) != c.syntax.DiskFile(file) {
		t.Fatal("pool did not separate native compilation profiles")
	}
	a.changeDocument("textDocument/didOpen", params{Document: document{URI: file, Version: 1, Text: "\n" + header}})
	check(a.syntax, 2)
	check(b.syntax, 3)
	check(c.syntax, 1)
	a.close()
	b.close()
	c.close()
	if len(p.files) > 0 {
		t.Fatal("native pool retained closed sessions")
	}
	for _, tc := range []struct {
		flag string
		line uint32
	}{{"-UENABLE", 3}, {"-DENABLE", 1}} {
		window := window(tc.flag, tc.line)
		if stats := window.cache.Stats(); stats.Files.Hits != 2 || stats.Writes != 0 {
			t.Errorf("cold cache for same flags: %+v", stats)
		}
		window.close()
		var snap snapshot
		if _, failure := snap.initialize(t.Context(), init); failure != nil {
			t.Fatal(failure)
		}
		check(snap.syntax, tc.line)
		snap.handle.Close()
	}
}

func TestInvalidNativeFlags(t *testing.T) {
	var init params
	init.RootURI = fileURI(t.TempDir())
	init.Options.FallbackFlags = []string{"-D"}
	s := &session{workspace: *memoryWorkspace(&Pool{})}
	t.Cleanup(s.close)
	if _, failure := s.initialize(init); failure == nil || failure.Code != -32602 || s.initialized {
		t.Fatalf("session accepted bad flags %v", failure)
	}
	var snap snapshot
	if _, failure := snap.initialize(t.Context(), init); failure == nil || failure.Code != -32602 || snap.handle != nil {
		t.Fatalf("snapshot accepted bad flags %v", failure)
	}
}
