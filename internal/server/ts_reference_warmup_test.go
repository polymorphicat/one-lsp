package server

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"testing"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

func TestTSReferenceWarmupUsesBoundedCursorHint(t *testing.T) {
	root, p := tsProjectFixture(t, 1)
	s := tsSession(t, root)
	s.ctx = t.Context()
	s.changeDocument("textDocument/didOpen", p)
	m := s.manifest
	// Reach the workspace threshold without growing the script project.
	// An attempted build initializes the editor before checking project size.
	for i := range tsProjectMinCallers {
		m.discover(filepath.Join(root, fmt.Sprintf("other%d.go", i)))
	}
	name := filepath.ToSlash(filePath(p.Document.URI))
	config := filepath.ToSlash(filepath.Join(root, "tsconfig.json"))
	at := tsbridge.Position(p.Position)
	other := at
	other.Character++
	for _, tc := range []struct {
		active   string
		position tsbridge.Position
		project  *tsProjectRevision
		skip     bool
	}{
		{name + ".ts", at, nil, false},
		{name, other, nil, false},
		{name, at, &tsProjectRevision{}, false},
		{name, at, nil, true},
	} {
		m.tsEditor = nil
		entry := newTSReferenceCache(tsbridge.Site{Path: name}, config, tc.active, tsbridge.MemberQuery{At: tc.position})
		entry.project = tc.project
		entry.inputs[name] = sha256.Sum256([]byte("old text"))
		entry.sites = []tsbridge.Site{{Path: name}}
		head := newTSReferenceCache(tsbridge.Site{}, config, "other.ts", tsbridge.MemberQuery{At: at})
		head.older = entry
		m.tsReferences = head
		s.startTSReferenceSearch(p.Document.URI, p.Position)
		if (m.tsEditor == nil) != tc.skip || m.tsReferences != head || head.older != entry {
			t.Fatalf("unexpected warmup or cache promotion for %+v", tc)
		}
		if tc.skip {
			// The right cursor with stale input bytes is still a miss. The
			// provider must reject the bogus site and find the real caller.
			s.betweenBatches = func() {}
			checkProjectCallers(t, s, p, 1)
		}
	}
}
