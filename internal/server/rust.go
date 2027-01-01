package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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
	s.rust.Resume(path, s.rustInput)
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
		if err := s.rust.LoadWithOptions(root, path, paths, s.rustInput, rust.SDK(), s.rustOptions); err != nil {
			s.rust.Close()
			return nil, protocol.Check{State: "incomplete", Reason: "rustProjectUnavailable"}
		}
	}
	return s.rust.Query(path, rust.Request{
		Method: method, Position: p.Position, Range: p.Range,
		NewName: p.NewName, IncludeDeclaration: p.Context.IncludeDeclaration,
	})
}

func (s *session) rustInput(path string) ([]byte, error) {
	if s.ctx != nil && s.ctx.Err() != nil {
		return nil, s.ctx.Err()
	}
	if d, ok := s.open[fileURI(path)]; ok {
		return []byte(d.Text), nil
	}
	return readInput(path)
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

// A lexical declaration may be hidden by a cfg, or refer to a different
// receiver. Only use the cold index if the complete answer is unambiguous.
func (s *session) rustColdLocations(method, uri string, p params) ([]protocol.Location, bool) {
	o := s.rustOptions
	if o.AllFeatures || o.AllTargets || o.SetTest || len(o.Cfgs) != 0 {
		return nil, false
	}
	v := s.typeView()
	hits, ok := v.rustSourceLocations(method, uri, p)
	if !ok || s.verifyCargoInputs(containingRoot(s.roots, filePath(uri))) != nil {
		return nil, false
	}
	return hits, true
}

// Both transports use the same declaration and cfg checks, reading from
// their own view of the files and unsaved buffers.
func (s *typeView) rustSourceLocations(method, uri string, p params) ([]protocol.Location, bool) {
	at := p.Position
	if method == "textDocument/references" && !s.syntax.RustFreeFunction(uri, at) && !s.syntax.RustMacroBinding(uri, at) {
		return nil, false
	}
	seen := map[string]bool{}
	if s.rustConditional(filePath(uri), seen) {
		return nil, false
	}
	hits := s.syntax.Definition(uri, at)
	if len(hits) != 1 || s.rustConditional(filePath(hits[0].URI), seen) {
		return nil, false
	}
	if method == "textDocument/references" {
		hits = s.syntax.References(s.ctx, uri, at, p.Context.IncludeDeclaration)
		for _, hit := range hits {
			if s.rustConditional(filePath(hit.URI), seen) {
				return nil, false
			}
		}
	}
	return hits, true
}

// A gate can live in a declaration, a caller, or an ancestor module. Check
// only known sources. Treat a stale or unreadable index as inconclusive.
func (s *typeView) rustConditional(path string, seen map[string]bool) bool {
	if seen[path] {
		return false
	}
	conditional := func(path string) bool {
		if seen[path] || !s.manifest.known(path) {
			return false
		}
		seen[path] = true
		data := s.read(path)
		return data == nil || bytes.Contains(data, []byte("cfg"))
	}
	if conditional(path) {
		return true
	}
	root := containingRoot(s.roots, path)
	for dir := filepath.Dir(path); root != ""; dir = filepath.Dir(dir) {
		if conditional(filepath.Join(dir, "mod.rs")) || conditional(filepath.Join(dir, "lib.rs")) ||
			conditional(filepath.Join(dir, "main.rs")) {
			return true
		}
		if dir == root || dir == filepath.Dir(dir) {
			break
		}
		if conditional(dir + ".rs") {
			return true
		}
	}
	return false
}

// Restore saved content while another editor is using the project. On a
// clean last close, allow a short handoff to the next file in the project.
func (s *session) restoreRustSource(path string, data []byte) bool {
	if data == nil || !s.rust.Contains(path) {
		return false
	}
	for uri := range s.open {
		if s.rust.Contains(filePath(uri)) {
			s.rust.Change(path, string(data))
			return true
		}
	}
	return s.rust.Suspend(path, data, 750*time.Millisecond)
}

// A late request on a closed document can briefly reactivate the graph.
// Restore the idle deadline after the complete request, including any
// follow-up validation needed by a rename.
func (s *session) finishClosedRustQuery(path string) {
	if !s.rust.Contains(path) {
		return
	}
	data, err := s.rustInput(path)
	if err != nil || !s.restoreRustSource(path, data) {
		s.rust.Close()
	}
}

func (s *session) rustNavigation(method, uri string, p params) (any, bool) {
	switch method {
	case "textDocument/definition", "textDocument/declaration", "textDocument/references":
		if !s.accepts(filePath(uri)) {
			return []protocol.Location{}, true
		}
		if method != "textDocument/declaration" && s.rust.PendingClose() == nil && !s.rust.Contains(filePath(uri)) {
			if hits, ok := s.rustColdLocations(method, uri, p); ok {
				return hits, true
			}
		}
		raw, check := s.rustQuery(uri, method, p)
		// Partial expansion can report only the import of an explicit macro,
		// even when the use and a generated member have exact source spans.
		if check.Reason == "rustProcMacroPartial" && s.syntax.RustMacroBinding(uri, p.Position) {
			if hits, ok := s.rustColdLocations(method, uri, p); ok {
				return hits, true
			}
		}
		if len(raw) == 0 || string(raw) == "null" {
			return []protocol.Location{}, true
		}
		return raw, true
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

// A checkout can change which package an import names without editing the
// caller. Never trust a saved lexical binding from a different Cargo view.
func (s *session) verifyCargoInputs(root string) error {
	for uri, key := range s.seen {
		if !strings.HasSuffix(uri, "Cargo.toml") && !strings.HasSuffix(uri, "Cargo.lock") {
			continue
		}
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
	return nil
}

// The semantic graph is loaded on demand, possibly before the lexical index
// has read the closed callers. Refuse edits if either view is out of date or
// the graph skipped an entire target containing potential callers.
func (s *session) verifyRustRenameInputs(path, old string) error {
	root := containingRoot(s.roots, path)
	if err := s.verifyCargoInputs(root); err != nil {
		return err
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
