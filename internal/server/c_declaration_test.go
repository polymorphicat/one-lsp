package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestColdCDeclarationAndCallers(t *testing.T) {
	root := t.TempDir()
	const header = "struct A { int key; };\nint read(int n);"
	const call = "int run(struct A item){return read(item.key);}"
	const main = "#include \"wrapper.h\"\nint read(int n){return n;}\n" + call
	files := map[string]string{
		"main.c": main, "caller.c": "#include \"api.h\"\n" + call, "api.h": header,
		"wrapper.h": "#include \"api.h\"\n#include \"extra.h\"\n", "extra.h": "int spare(void);",
	}
	for i := range 36 {
		files[fmt.Sprintf("unused%d.c", i)] = "static int temp;\n"
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	blobs := blobManifest{}
	for name, body := range files {
		write(name, body)
		blobs[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(body), body))))
	}
	s := &snapshot{}
	opts := obj{"snapshotRootUri": fileURI(root), "gitBlobs": blobs, "indexMode": onDemand, "referenceCoverageVersion": 1, "snapshotRevision": "one"}
	init := snapshotRequest(t, s, "initialize", obj{"initializationOptions": opts}, 0).(obj)
	defer s.handle.Close()
	if init["capabilities"].(obj)["declarationProvider"] != true {
		t.Fatal("declaration unsupported")
	}
	snapshotRequest(t, s, "initialized", nil, 0)
	q := snapshotQuery(s.uri("main.c"), 2, strings.Index(call, "read"))
	write("api.h", "int read(double n);")
	snapshotRequest(t, s, "textDocument/declaration", q, -32003)
	write("api.h", header)
	check := func(method, filename string, line int, query obj) {
		t.Helper()
		got := snapshotRequest(t, s, "textDocument/"+method, query, 0).([]protocol.Location)
		if len(got) != 1 || got[0].URI != s.uri(filename) || int(got[0].Range.Start.Line) != line {
			t.Fatalf("%s got %v", method, got)
		}
	}
	check("declaration", "api.h", 1, q)
	check("definition", "main.c", 1, q)
	field := snapshotQuery(s.uri("main.c"), 2, strings.Index(call, "key"))
	check("definition", "api.h", 0, field)
	if s.manifest.loaded != 3 {
		t.Fatalf("declaration eagerly loaded %d files", s.manifest.loaded)
	}
	for _, test := range []struct {
		point obj
		count int
	}{
		{q, 4}, {snapshotQuery(s.uri("api.h"), 1, 4), 4}, {field, 3},
	} {
		test.point["context"] = obj{"includeDeclaration": true}
		got := snapshotRequest(t, s, "textDocument/references", test.point, 0).([]protocol.Location)
		if len(got) != test.count || s.manifest.loaded != 4 {
			t.Fatalf("references got %v, loaded %d", got, s.manifest.loaded)
		}
	}
	refs := snapshotRequest(t, s, "textDocument/references", q, 0).([]protocol.Location)
	coverage := snapshotRequest(t, s, "oneLsp/referencesWithCoverage", q, 0).(obj)
	if !slices.Equal(refs, coverage["locations"].([]protocol.Location)) || coverage["coverage"].(obj)["symbolResolved"] != true {
		t.Fatal(coverage)
	}
}

func TestCDeclarationOverlay(t *testing.T) {
	s, _ := createSnapshot(t, map[string]string{"api.h": "int convert(int n);", "file.c": "#include \"api.h\"\nint convert(int n){return n;}"})
	api, src := s.uri("api.h"), s.uri("file.c")
	check := func(want string) {
		t.Helper()
		got := snapshotRequest(t, s, "textDocument/declaration", snapshotQuery(src, 1, 4), 0).([]protocol.Location)
		if len(got) != 1 || got[0].URI != want {
			t.Fatal(got)
		}
	}
	check(api)
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{"uri": api, "version": 1, "text": "int convert(float n);"}}, 0)
	check(src)
	snapshotRequest(t, s, "textDocument/didClose", snapshotQuery(api, 0, 0), 0)
	check(api)
}
