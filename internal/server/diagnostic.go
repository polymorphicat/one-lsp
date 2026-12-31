package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

func diagnosticProvider() any {
	return map[string]any{"identifier": "one-lsp", "interFileDependencies": true, "workspaceDiagnostics": false}
}

// One ordered worker per connection. Compute the current result before
// comparing previousResultId: an unchanged caller may have a changed callee.
// The content ID is a validator, never a key to another session's data.
func diagnosticReport(uri, prev string, version *int, m *manifest, g *golang.Index, j *jvm.Index, l *lexical.Index) any {
	path := filePath(uri)
	check := protocol.Check{State: "notChecked", Reason: "noSource"}
	var items []protocol.Diagnostic
	switch {
	case m.files[path] == protocol.Excluded:
		check.Reason = "buildConstraints"
	case !m.known(path):
	case language(path) == "go":
		check, items = g.Diagnostics(uri)
	case m.files[path] == protocol.Failed:
		check.Reason = "readFailed"
	case jvm.BuildLanguage(path) == "maven":
		check.Reason = "unsupportedLanguage"
	case language(path) == "lexical":
		check = protocol.Check{State: "syntaxOnly"}
		items = l.Problems(uri)
		switch sourceLanguage(path) {
		case "lua":
			if !l.Partial(uri) {
				check = protocol.Check{State: "incomplete", Engine: "one-lsp-lua", Reason: "luaStaticChecks"}
			}
		case "shellscript":
			if !l.Partial(uri) {
				check = protocol.Check{State: "incomplete", Engine: "one-lsp-shell", Reason: "shellUnquotedExpansion"}
			}
		case "rust":
			check = protocol.Check{State: "incomplete", Reason: "rustSyntaxAndLiteralArgumentsOnly"}
		}
	case language(path) == "jvm":
		check = protocol.Check{State: "syntaxOnly"}
		items = j.Problems(uri)
	}
	return checkedReport(version, prev, check, items)
}

func checkedReport(version *int, prev string, check protocol.Check, items []protocol.Diagnostic) any {
	if items == nil {
		items = []protocol.Diagnostic{}
	}
	result := map[string]any{"version": version, "oneLsp": check, "items": items}
	b, _ := json.Marshal(result)
	digest := sha256.Sum256(b)
	id := hex.EncodeToString(digest[:16])
	result["resultId"] = id
	if prev == id {
		result["kind"] = "unchanged"
		delete(result, "items")
	} else {
		result["kind"] = "full"
	}
	return result
}

func (s *session) diagnostic(uri string, p params) any {
	var version *int
	if opened, ok := s.open[uri]; ok {
		version = &opened.Version
	}
	if check, items, ok := s.sourceDiagnostics(uri); ok {
		s.pulledDiagnostics = true
		return checkedReport(version, p.PreviousResultID, check, items)
	}
	if language(filePath(uri)) == "go" && s.enabled("go") {
		s.pulledDiagnostics = true
	}
	if rust.Available && sourceLanguage(filePath(uri)) == "rust" && s.enabled("rust") && s.manifest.known(filePath(uri)) && s.inScope(filePath(uri)) {
		s.pulledDiagnostics = true
		raw, check := s.rustQuery(uri, "textDocument/diagnostic", p)
		var items []protocol.Diagnostic
		if len(raw) == 0 || json.Unmarshal(raw, &items) != nil {
			items = s.syntax.Problems(uri)
		}
		return checkedReport(version, p.PreviousResultID, check, items)
	}
	return diagnosticReport(uri, p.PreviousResultID, version, s.manifest, s.goIndex, s.index, s.syntax)
}
