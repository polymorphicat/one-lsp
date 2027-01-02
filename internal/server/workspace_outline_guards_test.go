package server

import (
	"context"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestWorkspaceOutlineCancelAfterSelection(t *testing.T) {
	s, search, doc := outlineInputs(t)
	s.ctx = t.Context()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	doc.ctx = ctx
	doc.done = func() { calls++ }
	ch := make(chan incoming, 1)
	ch <- doc
	q := interactiveReads{messages: ch}
	selected := q.beforeWorkspaceSearch(s, search)
	if string(selected.req.ID) != "2" {
		t.Fatal("expected selected open outline")
	}
	cancel()
	if _, err := s.executeFrame(selected, nil); err == nil || err.Code != -32800 || calls != 1 || s.ctx != t.Context() {
		t.Fatal("cancellation, request ownership or context restoration lost")
	}
	if later, ok := q.queued(); !ok || string(later.req.ID) != "1" {
		t.Fatal("cancellation swallowed the pending workspace request")
	}
}

func TestWorkspaceOutlineEligibility(t *testing.T) {
	for _, mode := range []string{"closed", "unknown", "partial", "failed", "out-of-scope", "disabled", "cached", "preload", "small", "flat", "shutdown", "uninitialized", "nested", "pending"} {
		t.Run(mode, func(t *testing.T) {
			s, search, doc := outlineInputs(t)
			ch := make(chan incoming, 1)
			ch <- doc
			q := interactiveReads{messages: ch}
			uri, _ := plainSymbolFrame(doc)
			path := filePath(uri)
			switch mode {
			case "closed":
				delete(s.open, uri)
			case "unknown":
				delete(s.manifest.files, path)
			case "partial":
				d := s.open[uri]
				d.parseState = protocol.Partial
				s.open[uri] = d
			case "failed":
				s.manifest.files[path] = protocol.Failed
			case "out-of-scope":
				s.roots = nil
			case "disabled":
				s.languages = []string{"typescript"}
			case "cached":
				s.manifest.symbolScans = map[symbolScan]bool{{word: "active"}: true}
			case "preload":
				s.manifest.mode = "preload"
			case "small":
				s.manifest.loaded = len(s.manifest.files) - 1
			case "flat":
				s.hierarchicalSymbols = false
			case "shutdown":
				s.shutdown = true
			case "uninitialized":
				s.initialized = false
			case "nested":
				q.waiting = true
			case "pending":
				q.pending = &incoming{invalid: true}
			}
			if f := q.beforeWorkspaceSearch(s, search); string(f.req.ID) != "1" {
				t.Fatal("unsafe read passed workspace search")
			}
			if mode == "pending" && (q.pending == nil || !q.pending.invalid || len(ch) != 1) {
				t.Fatal("barrier overwritten")
			}
			if len(ch) == 0 && (q.pending == nil || string(q.pending.req.ID) != "2") {
				t.Fatal("outline lost")
			}
		})
	}
}
