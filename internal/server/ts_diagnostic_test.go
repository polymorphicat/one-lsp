package server

import (
	"testing"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func TestTypeScriptCompilerSyntaxOverlay(t *testing.T) {
	const valid = "const n = 0o12;"
	s, _ := createSnapshot(t, map[string]string{"main.ts": valid})
	uri := s.uri("main.ts")
	query := snapshotQuery(uri, 0, 0)
	diagnostic := func() obj {
		t.Helper()
		return snapshotRequest(t, s, "textDocument/diagnostic", query, 0).(obj)
	}
	snapshotRequest(t, s, "textDocument/didOpen", obj{"textDocument": obj{
		"uri": uri, "version": 1,
		"text": "// @ts-nocheck\r\n'😀'; const n = 012;\r\nconst label: string = n;",
	}}, 0)
	report := diagnostic()
	check := report["oneLsp"].(protocol.Check)
	items := report["items"].([]protocol.Diagnostic)
	if check.Reason != "typescriptCheckDisabled" || len(items) != 1 || items[0].Code != "TS1121" ||
		items[0].Severity != 1 || items[0].Source != "typescript-go" ||
		items[0].Range.Start != (protocol.Position{Line: 1, Character: 16}) ||
		items[0].Range.End != (protocol.Position{Line: 1, Character: 19}) {
		t.Fatalf("unexpected syntax error or range: %+v", report)
	}
	query["previousResultId"] = report["resultId"]
	if got := diagnostic(); got["kind"] != "unchanged" {
		t.Fatal(got)
	}
	snapshotRequest(t, s, "textDocument/didChange", obj{
		"textDocument":   obj{"uri": uri, "version": 2},
		"contentChanges": []obj{{"text": "const n = ;"}},
	}, 0)
	// The recovery parser already warns here. Do not report the same
	// incomplete statement a second time through the compiler.
	report = diagnostic()
	items = report["items"].([]protocol.Diagnostic)
	if report["oneLsp"].(protocol.Check).State != "syntaxOnly" || len(items) != 1 || items[0].Code != "syntax" {
		t.Fatalf("duplicate recovery diagnostics: %+v", report)
	}
	snapshotRequest(t, s, "textDocument/didClose", query, 0)
	if got := diagnostic(); got["kind"] != "full" || len(got["items"].([]protocol.Diagnostic)) != 0 {
		t.Fatalf("stale syntax error on close: %+v", got)
	}
}
