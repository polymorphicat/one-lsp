package golang

import (
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestQualifiedCallerCacheLifetime(t *testing.T) {
	const use = "package caller\nimport \"app.dev/lib\"\nvar _ = lib.Read"
	idx, uri := example(t, map[string]string{
		"go.mod":     "module app.dev\n",
		"lib/lib.go": "package lib\nfunc Read(){}",
		"use.go":     use,
	})
	dir := filepath.Dir(protocol.FilePath(uri("lib/lib.go")))
	caller := uri("use.go")
	prepare := func() {
		t.Helper()
		base := idx.Usage().Bytes
		noop := func(string) {}
		idx.PrepareFunctionCallers(dir, "Read", noop, noop, func() bool { return false })
		if !idx.HasFunctionCallers(dir, "Read") || len(idx.callers.hits) != 1 {
			t.Fatal("missing checked selector")
		}
		if got := idx.Usage().Bytes - base; got == 0 || got > 1<<20 {
			t.Fatal("invalid selector accounting", got)
		}
		// Even a single generated file must not grow the retained data
		// beyond its budget.
		bytes := idx.callers.bytes
		idx.callers.remember(idx.files[protocol.FilePath(caller)], make([]protocol.Location, 1<<16))
		if idx.callers.bytes != bytes {
			t.Fatal("retained oversized list")
		}
	}
	prepare()
	idx.Update(caller, []byte("\n"+use), true)
	if idx.callers != nil {
		t.Fatal("stale overlay spans")
	}
	prepare()
	idx.Config(protocol.FilePath(uri("go.mod")), []byte("module app.dev\n"))
	if idx.callers != nil {
		t.Fatal("stale module bindings")
	}
	prepare()
	idx.Remove(caller)
	if idx.callers != nil {
		t.Fatal("held removed source")
	}
}
