package server

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestReferenceScopeIsPinnedToRequest(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":        "module example.org/demo\ngo 1.24\n",
		"lib/lib.go":    "package lib\nfunc Value() int{return 7}",
		"app/use.go":    "package app\nimport \"example.org/demo/lib\"\nvar X=lib.Value()",
		"caller/use.go": "package caller\nimport \"example.org/demo/lib\"\nvar X=lib.Value()",
		"bad/bad.go": `package bad
import ("example.org/demo/lib"; _ "example.org/unavailable")
var X = lib.Value()`,
		"x.go": "//go:build never_enabled\n\npackage x",
	}
	for path, body := range files {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var prev string
	for _, tc := range []struct{ entries, checked, excluded, incomplete int }{
		{2, 1, 0, 0}, // only the definition
		{4, 3, 0, 0}, // two callers
		{5, 3, 1, 0}, // build constraints
		{6, 3, 1, 1}, // third caller with a missing import
	} {
		n := tc.entries
		s := &snapshot{}
		blobs := blobManifest{}
		for _, f := range []string{"go.mod", "lib/lib.go", "app/use.go", "caller/use.go", "x.go", "bad/bad.go"}[:n] {
			data := files[f]
			blobs[f] = fmt.Sprintf("%x", sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(data), data))))
		}
		snapshotRequest(t, s, "initialize", obj{"initializationOptions": obj{"snapshotRootUri": fileURI(root), "gitBlobs": blobs, "indexMode": "onDemand", "referenceCoverageVersion": 1, "snapshotRevision": "A"}}, 0)
		snapshotRequest(t, s, "initialized", nil, 0)
		q := snapshotQuery(s.uri("lib/lib.go"), 1, 5)
		raw, _ := json.Marshal(q)
		req := request{ID: json.RawMessage("19"), Method: "oneLsp/referencesWithCoverage", Params: raw}
		res, err := s.dispatch(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		first, _ := json.Marshal(res)
		coverage := res.(obj)["coverage"].(obj)
		candidates := tc.checked + tc.incomplete
		checks := coverage["candidateChecks"].(*golang.ReferenceChecks)
		if checks.Candidates != candidates || checks.Checked != tc.checked || checks.Incomplete != tc.incomplete || checks.WithErrors != tc.incomplete || checks.Unavailable != 0 {
			t.Fatal(checks)
		}
		if tc.incomplete > 0 && coverage["reason"] != "candidateErrors" {
			t.Fatal(coverage)
		}
		if coverage["manifestId"] == prev || coverage["revision"] != "A" || string(coverage["requestId"].(json.RawMessage)) != "19" || coverage["repository"] != "unknown" || coverage["symbolResolved"] != true || coverage["parsed"] != candidates || coverage["excluded"] != tc.excluded {
			t.Fatal(coverage)
		}
		prev = coverage["manifestId"].(string)
		standard := snapshotRequest(t, s, "textDocument/references", q, 0).([]protocol.Location)
		if len(standard) != candidates-1 || len(res.(obj)["locations"].([]protocol.Location)) != len(standard) {
			t.Fatal(res, standard)
		}
		snapshotRequest(t, s, "textDocument/diagnostic", q, 0)
		snapshotRequest(t, s, "textDocument/rename", q, -32601)
		snapshotRequest(t, s, "textDocument/codeAction", q, -32601)
		snapshotRequest(t, s, "oneLsp/referencesWithCoverage", snapshotQuery(s.uri("hidden.go"), 1, 0), -32602)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, failure := s.dispatch(ctx, req)
		if failure == nil || failure.Code != -32800 {
			t.Fatal(failure)
		}
		later, _ := json.Marshal(res)
		if string(first) != string(later) {
			t.Fatal("mutated query evidence")
		}
		snapshotRequest(t, s, "shutdown", nil, 0)
	}
}
