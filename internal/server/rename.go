package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

func (w *workspace) renameSource(path string) bool {
	_, supported := reservedNames[sourceLanguage(path)]
	return (supported || language(path) == "go") && w.accepts(path) && w.inScope(path) && w.manifest.known(path)
}

func (s *session) renameSites(uri string, at protocol.Position, name string) (string, protocol.Range, []protocol.Location, error) {
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if language(filePath(uri)) == "jvm" {
		return s.index.RenameSites(ctx, uri, at, name)
	}
	lang := sourceLanguage(filePath(uri))
	if lang == "javascript" || lang == "typescript" {
		if r, alias, err := s.scriptAlias(uri, at, name); alias || err != nil {
			return r.Name, tsRange(r.Range), tsSites(r), err
		}
	}
	if lang == "typescript" {
		v := s.typeView()
		if r, ok := v.tsMember(uri, tsbridge.MemberQuery{Method: "textDocument/rename", At: tsbridge.Position(at), NewName: name}); ok {
			return r.Name, tsRange(r.Range), tsSites(r), nil
		}
	}
	if rust.Available && sourceLanguage(filePath(uri)) == "rust" && !s.syntax.RustFreeFunction(uri, at) {
		plan, err := s.rustMethodRename(uri, at, name)
		if err != nil || plan.Old != "" {
			return plan.Old, plan.Range, plan.Sites, err
		}
	}
	return s.syntax.RenameSites(ctx, uri, at, name, s.renameText)
}

func (s *session) prepareRename(uri string, at protocol.Position) any {
	path := filePath(uri)
	if !s.renameSource(path) {
		return nil
	}
	if language(path) == "go" {
		return s.goIndex.PrepareRename(uri, at)
	}
	old, span, _, err := s.renameSites(uri, at, "")
	if err != nil {
		return nil
	}
	text, err := s.renameText(uri)
	spelling, _, ok := (&protocol.IdentifierCursor{Text: text}).Read(span)
	if err != nil || !ok || spelling != old {
		return nil
	}
	return map[string]any{"range": span, "placeholder": old}
}

// Re-read closed files against the exact content key used to build the
// session's index. Never substitute a disk version for an editor overlay.
func (s *session) renameText(uri string) (string, error) {
	path := filePath(uri)
	if !s.renameSource(path) || s.manifest.files[path] != protocol.Parsed {
		return "", errors.New("rename requires a parsed workspace source")
	}
	if d, ok := s.open[uri]; ok {
		return d.Text, nil
	}
	b, err := readInput(path)
	if err != nil || s.seen[uri] != fileKey(path, b) {
		return "", fmt.Errorf("source changed since indexing: %s", path)
	}
	return string(b), nil
}

func (s *session) rename(uri string, p params) (any, *rpcError) {
	path := filePath(uri)
	if !s.renameSource(path) {
		return nil, &rpcError{-32803, "rename requires a workspace source"}
	}
	if language(path) == "go" {
		return s.goRename(uri, p)
	}
	if !validRenameName(sourceLanguage(path), p.NewName) {
		return nil, &rpcError{-32803, "expected a non-reserved identifier"}
	}
	old, span, sites, err := s.renameSites(uri, p.Position, p.NewName)
	if err != nil {
		return nil, &rpcError{-32803, err.Error()}
	}
	if old == p.NewName {
		return s.edit(map[string][]protocol.TextEdit{}), nil
	}
	if !slices.Contains(sites, protocol.Location{URI: uri, Range: span}) {
		return nil, &rpcError{-32803, "rename did not resolve the selected identifier"}
	}
	changes, err := s.renameChanges(path, sites, old, p.NewName)
	if err != nil {
		return nil, &rpcError{-32803, err.Error()}
	}
	return s.edit(changes), nil
}

// A file with no returned edits can still hide new callers or conflicts.
// Check the whole loaded family with one reusable buffer and no retained text.
func (s *session) verifyRenameInputs(path string) error {
	related := s.syntax.RelatedFiles(path)
	if language(path) == "jvm" {
		related = func(p string) bool {
			_, source := reservedNames[sourceLanguage(p)]
			return source && language(p) == "jvm"
		}
	}
	read := candidateReader()
	for p, state := range s.manifest.files {
		if s.ctx != nil && s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if !related(p) || !s.inScope(p) {
			continue
		}
		if state != protocol.Parsed {
			return fmt.Errorf("incomplete rename index: %s", p)
		}
		uri := fileURI(p)
		if _, open := s.open[uri]; !open {
			b, err := read(p)
			if err != nil || s.seen[uri] != fileKey(p, b) || !s.rust.MatchesDisk(p, b) {
				return fmt.Errorf("source changed since indexing: %s", p)
			}
		}
	}
	return nil
}

func (s *session) renameChanges(path string, sites []protocol.Location, old, name string) (map[string][]protocol.TextEdit, error) {
	if err := s.verifyRenameInputs(path); err != nil {
		return nil, err
	}
	changes := make(map[string][]protocol.TextEdit)
	for _, site := range sites {
		changes[site.URI] = append(changes[site.URI], protocol.TextEdit{Range: site.Range, NewText: name})
	}
	for uri, edits := range changes {
		if !validRenameName(sourceLanguage(filePath(uri)), name) {
			return nil, fmt.Errorf("invalid identifier in %s", uri)
		}
		text, err := s.renameText(uri)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(edits, func(a, b protocol.TextEdit) int {
			return protocol.Compare(a.Range.Start, b.Range.Start)
		})
		edits = slices.Compact(edits)
		if !matchesRenameEdits(text, edits, old) {
			return nil, fmt.Errorf("overlapping or stale rename edits in %s", uri)
		}
		changes[uri] = edits
	}
	return changes, nil
}

func matchesRenameEdits(text string, edits []protocol.TextEdit, old string) bool {
	cursor := protocol.IdentifierCursor{Text: text}
	for _, edit := range edits {
		if spelling, _, ok := cursor.Read(edit.Range); !ok || spelling != old {
			return false
		}
	}
	return true
}
