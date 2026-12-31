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
	"github.com/polymorphicat/one-lsp/internal/syntax"
)

// Force a cold lookup from a pinned revision. No window opens or updates files
// on the snapshot's behalf. Replacing an input must not silently mix versions.
func TestPinnedMemberQueries(t *testing.T) {
	for _, tc := range []struct {
		caller, code, library, source, use, want string
	}{
		{"use.ts", tsUse, "types.ts", tsUnion, "data.toUpperCase", "data: string"},
		{"use.cpp", "#include \"lib.hpp\"\nint f(const Base& v){ return v.width(); }", "lib.hpp",
			"struct Base { virtual int width() const = 0; };", "width()", "width()"},
		{"math.cpp", "#include \"api.hpp\"\nint f(){return value(3.5);}", "api.hpp",
			"inline int value(int x){return x;}\ninline int value(double x){return int(x);}", "value(3.5)", "value(double"},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ids := blobManifest{}
			for name, body := range map[string]string{tc.caller: tc.code, tc.library: tc.source} {
				write(name, body)
				ids[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("blob %d\x00%s", len(body), body))))
			}
			s := &snapshot{}
			snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{
				"snapshotRootUri": fileURI(root), "gitBlobs": ids, "indexMode": onDemand, "referenceCoverageVersion": 1, "snapshotRevision": "first",
			}}, 0)
			defer s.handle.Close()
			snapshotRequest(t, s, "initialized", nil, 0)
			at := func(text, token string) protocol.Position {
				index := strings.Index(text, token)
				if index < 0 {
					t.Fatalf("missing token %q", token)
				}
				return syntax.Positions([]byte(text))(index)
			}
			pos := at(tc.code, tc.use)
			q := snapshotQuery(s.uri(tc.caller), int(pos.Line), int(pos.Character))
			check := func() {
				t.Helper()
				defs := snapshotRequest(t, s, "textDocument/definition", q, 0).([]protocol.Location)
				if len(defs) != 1 || defs[0].URI != s.uri(tc.library) || defs[0].Range.Start != at(tc.source, tc.want) {
					t.Fatalf("wrong target %v", defs)
				}
			}
			check()
			refs := snapshotRequest(t, s, "textDocument/references", q, 0).([]protocol.Location)
			covered := snapshotRequest(t, s, "oneLsp/referencesWithCoverage", q, 0).(obj)
			if !slices.ContainsFunc(refs, func(ref protocol.Location) bool { return ref.URI == s.uri(tc.caller) && ref.Range.Start == pos }) ||
				!slices.Equal(refs, covered["locations"].([]protocol.Location)) || covered["coverage"].(obj)["symbolResolved"] != true {
				t.Fatalf("references %v, coverage %v", refs, covered)
			}
			write(tc.library, "\n"+tc.source)
			for _, method := range []string{"textDocument/definition", "textDocument/references", "oneLsp/referencesWithCoverage"} {
				snapshotRequest(t, s, method, q, -32003)
			}
			write(tc.library, tc.source)
			check()
		})
	}
}
