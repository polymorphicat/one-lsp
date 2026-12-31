package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// Only ordinary workspaces use rust-src. A pinned snapshot never consults
// this code or falls through to the user's SDK, environment or module cache.
func (s *session) rustQuery(uri, method string, p params) (json.RawMessage, protocol.Check) {
	path := filePath(uri)
	if !rust.Available || !s.enabled("rust") || !s.inScope(path) || !s.manifest.known(path) {
		return nil, protocol.Check{State: "notChecked", Reason: "noSource"}
	}
	if s.manifest.files[path] == protocol.Failed {
		return nil, protocol.Check{State: "notChecked", Reason: "readFailed"}
	}
	if !s.rust.Contains(path) {
		root := containingRoot(s.roots, path)
		paths := []string{}
		for p := range s.manifest.files {
			if strings.HasSuffix(p, ".rs") && s.inScope(p) {
				paths = append(paths, p)
			}
		}
		for u := range s.seen {
			if cargoConfig(filePath(u)) {
				paths = append(paths, filePath(u))
			}
		}
		for u := range s.open {
			if cargoConfig(filePath(u)) && s.inScope(filePath(u)) {
				if _, ok := s.seen[u]; !ok {
					paths = append(paths, filePath(u))
				}
			}
		}
		read := func(p string) ([]byte, error) {
			if s.ctx != nil && s.ctx.Err() != nil {
				return nil, s.ctx.Err()
			}
			if d, ok := s.open[fileURI(p)]; ok {
				return []byte(d.Text), nil
			}
			return readInput(p)
		}
		if err := s.rust.Load(root, path, paths, read, rust.SDK()); err != nil {
			s.rust.Close()
			return nil, protocol.Check{State: "incomplete", Reason: "rustProjectUnavailable"}
		}
	}
	return s.rust.Query(path, rust.Request{
		Method: method, Position: p.Position, Range: p.Range,
		NewName: p.NewName, IncludeDeclaration: p.Context.IncludeDeclaration,
	})
}

func (s *session) changedSource(uri string) {
	if cargoConfig(filePath(uri)) {
		s.rust.Close()
		s.dirtyDiagnostics = true
	}
	if typedSource(filePath(uri)) {
		s.dirtyDiagnostics = true
	}
	if strings.HasSuffix(uri, ".rs") {
		s.dirtyDiagnostics = true
		if d, ok := s.open[uri]; ok {
			s.rust.Change(filePath(uri), d.Text)
		}
	}
}

// Cold queries can use the lightweight index. Once a graph is available,
// null indicates an unresolved symbol; an empty reference set is definitive.
func (s *session) rustNavigation(method, uri string, p params) (json.RawMessage, bool) {
	switch method {
	case "textDocument/definition", "textDocument/references":
		if !s.rust.Contains(filePath(uri)) {
			return nil, false
		}
		raw, _ := s.rustQuery(uri, method, p)
		resolved := len(raw) > 0 && string(raw) != "null" && (method == "textDocument/references" || string(raw) != "[]")
		return raw, resolved
	case "textDocument/inlayHint":
		if p.Range == nil {
			return nil, true
		}
		fallthrough
	case "oneLsp/expandMacro", "rust-analyzer/expandMacro", "textDocument/hover", "textDocument/completion", "textDocument/implementation", "textDocument/signatureHelp", "textDocument/typeDefinition":
		raw, _ := s.rustQuery(uri, method, p)
		return raw, true
	}
	return nil, false
}

type rustRenamePlan struct {
	Old      string
	Range    protocol.Range
	Sites    []protocol.Location
	Rejected bool
	Conflict bool
}

func (s *session) rustMethodRename(uri string, at protocol.Position, next string) (rustRenamePlan, error) {
	method := "textDocument/prepareRename"
	if next != "" {
		method = "textDocument/rename"
	}
	raw, check := s.rustQuery(uri, method, params{Position: at, NewName: next})
	var plan rustRenamePlan
	if json.Unmarshal(raw, &plan) != nil || plan.Rejected {
		return plan, errors.New("cannot verify Rust method rename")
	}
	if plan.Conflict {
		return plan, errors.New("new name conflicts with an existing Rust method")
	}
	if plan.Old == "" {
		return plan, nil // not an associated function
	}
	switch check.Reason {
	case "", "rustStdlibUnavailable", "standaloneRustFile":
	default:
		return plan, fmt.Errorf("incomplete Rust project: %s", check.Reason)
	}
	if next != "" && next != plan.Old {
		if err := s.verifyRustRenameInputs(filePath(uri), plan.Old); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

// The semantic graph is loaded on demand, possibly before the lexical index
// has read the closed callers. Refuse edits if either view is out of date or
// the graph skipped an entire target containing potential callers.
func (s *session) verifyRustRenameInputs(path, old string) error {
	root := containingRoot(s.roots, path)
	for uri, key := range s.seen {
		p := filePath(uri)
		if !cargoConfig(p) || containingRoot(s.roots, p) != root {
			continue
		}
		if _, open := s.open[uri]; open {
			continue
		}
		data, err := readInput(p)
		if err != nil || fileKey(p, data) != key {
			return fmt.Errorf("Cargo inputs changed since indexing: %s", p)
		}
	}
	related := s.syntax.RelatedFiles(path)
	for p := range s.manifest.files {
		if !related(p) || !s.inScope(p) {
			continue
		}
		if s.ctx != nil && s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if !s.rust.Contains(p) {
			text, err := s.renameText(fileURI(p))
			if err != nil || strings.Contains(text, old) {
				return fmt.Errorf("possible caller outside the Rust graph: %s", p)
			}
		}
	}
	return nil
}
