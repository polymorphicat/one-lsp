package server

import (
	"context"
	"path/filepath"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

func TestTSCallerEvidence(t *testing.T) {
	v, in, target := callerReadFixture(t)
	missing := false
	v.read = func(path string) []byte {
		switch filepath.Base(path) {
		case "f001.ts":
			return []byte("api.keep()")
		case "f200.ts":
			if missing {
				return nil
			}
		}
		return []byte(" ")
	}
	v.projectReader = func() tsProjectReader { return func(f *tsProjectInput, _ bool) []byte { return v.read(f.path) } }
	scan := func(size int) *tsReferenceCache {
		t.Helper()
		c := newTSReferenceCache(tsbridge.Site{Path: target}, in.config, target, tsbridge.MemberQuery{})
		c.size += size
		got, cached := v.scanTSCallers(in, target, "keep", false, c)
		if len(got) != 1 || filepath.Base(got[0].name) != "f001.ts" {
			t.Fatalf("incomplete answer %v", got)
		}
		return cached
	}
	c := scan(0)
	if c == nil || len(c.inputs) != 300 || !c.valid(&v, in, c.target, false) {
		t.Fatal("complete answer could not be rechecked")
	}
	if scan(tsReferenceCacheBudget-256) != nil {
		t.Fatal("exceeded answer budget")
	}
	missing = true
	if c.valid(&v, in, c.target, false) || scan(0) != nil {
		t.Fatal("accepted unavailable source")
	}
	missing = false
	in.loaded[filepath.ToSlash(filepath.Join(in.root, "f200.ts"))] = "api.keep()"
	if c.valid(&v, in, c.target, false) {
		t.Fatal("ignored current graph input")
	}
	delete(in.loaded, filepath.ToSlash(filepath.Join(in.root, "f200.ts")))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in.ctx = ctx
	if c.valid(&v, in, c.target, false) {
		t.Fatal("accepted cancelled verification")
	}
}
