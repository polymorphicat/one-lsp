package server

import (
	"context"
	"maps"
	"slices"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (s *session) edit(changes map[string][]protocol.TextEdit) any {
	if !s.versionedEdits {
		return map[string]any{"changes": changes}
	}
	edits := []any{}
	for _, uri := range slices.Sorted(maps.Keys(changes)) {
		var version *int
		if d, ok := s.open[uri]; ok {
			version = &d.Version
		}
		edits = append(edits, map[string]any{"textDocument": map[string]any{"uri": uri, "version": version}, "edits": changes[uri]})
	}
	return map[string]any{"documentChanges": edits}
}

func (s *session) canEdit(uri string) bool {
	path := filePath(uri)
	return language(path) == "go" && s.enabled("go") && s.inScope(path)
}

// Re-evaluate exclusions even for previously excluded files, but do not warm
// untouched directories just to switch a build tag.
func (s *session) configureGo(build golang.BuildOptions) (any, *rpcError) {
	if !s.enabled("go") {
		return nil, &rpcError{-32602, "Go is disabled"}
	}
	if err := s.goIndex.Reconfigure(build); err != nil {
		return nil, &rpcError{-32602, err.Error()}
	}
	s.manifest.prepared = nil
	for path, state := range s.manifest.files {
		if language(path) != "go" || state == "" {
			continue
		}
		uri := fileURI(path)
		delete(s.seen, uri)
		if d, open := s.open[uri]; open {
			s.update(d)
		} else {
			s.reload(uri)
		}
	}
	s.dirtyDiagnostics = true
	return s.stats(), nil
}

func (s *session) codeActions(uri string, only []string, load *loadQuery) []any {
	actions := []any{}
	if !s.canEdit(uri) || !slices.Contains(only, "source.organizeImports") && !slices.Contains(only, "source") {
		return actions
	}
	if edits := s.goIndex.OrganizeWithImports(uri, load.goImportLoader()); len(edits) > 0 {
		actions = append(actions, map[string]any{"title": "Organize Go imports", "kind": "source.organizeImports", "edit": s.edit(map[string][]protocol.TextEdit{uri: edits})})
	}
	return actions
}

func (s *session) impact(uri string, at protocol.Position) (any, *rpcError) {
	if !s.canEdit(uri) {
		return nil, &rpcError{-32602, "expected an indexed Go workspace document"}
	}
	result := s.goIndex.Impact(uri, at)
	for path, state := range s.manifest.files {
		if language(path) == "go" && (state == protocol.Partial || state == protocol.Failed || state == "") {
			result.Incomplete = true
			break
		}
	}
	return result, nil
}

func (s *session) goRename(uri string, p params) (any, *rpcError) {
	if !s.canEdit(uri) {
		return nil, &rpcError{-32803, "rename requires a Go workspace document"}
	}
	for path, state := range s.manifest.files {
		if language(path) == "go" && (state == protocol.Failed || state == "") {
			return nil, &rpcError{-32803, "incomplete Go workspace"}
		}
	}
	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	changes, err := s.goIndex.Rename(ctx, uri, p.Position, p.NewName)
	if err != nil {
		return nil, &rpcError{-32803, err.Error()}
	}
	for target := range changes {
		if !s.canEdit(target) {
			return nil, &rpcError{-32803, "edit outside workspace"}
		}
	}
	return s.edit(changes), nil
}
