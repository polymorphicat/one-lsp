package server

import (
	"context"
	"path/filepath"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type memberResult struct {
	sites    []protocol.Location
	resolved bool
}

// Plain and coverage requests must use identical bindings and revision checks.
// A handled empty result is significant (for example an ambiguous overload).
func (s *snapshot) memberLocations(ctx context.Context, method, uri string, p params, load *loadQuery) (*memberResult, *rpcError) {
	path := filePath(uri)
	var result *memberResult
	var v *typeView
	switch sourceLanguage(path) {
	case "rust":
		return s.rustLocations(ctx, method, path, p)
	case "typescript", "javascript":
		if method == "textDocument/declaration" {
			method = "textDocument/definition"
		}
		v = s.typeView(ctx)
		r, ok := v.tsMember(uri, tsbridge.MemberQuery{Method: method, At: tsbridge.Position(p.Position), IncludeDeclaration: p.Context.IncludeDeclaration})
		if ok {
			result = &memberResult{sites: tsSites(r), resolved: true}
		}
	case "cpp", "c":
		v = s.typeView(ctx)
		if method == "textDocument/typeDefinition" {
			sites := s.syntax.NativeTypeDefinition(ctx, uri, p.Position, v.read)
			result = &memberResult{sites: sites, resolved: len(sites) > 0}
			break
		}
		if sourceLanguage(path) == "c" && (method == "textDocument/definition" || method == "textDocument/implementation") {
			if body, ok := s.syntax.CBody(ctx, uri, p.Position, load.cBodies); ok {
				result = &memberResult{sites: []protocol.Location{body}, resolved: true}
				break
			}
		}
		if sourceLanguage(path) == "c" && filepath.Ext(path) != ".h" {
			return nil, nil
		}
		r, ok := s.syntax.CPPQuery(ctx, uri, p.Position, method, p.Context.IncludeDeclaration, v.read, load.cppSearch)
		if ok {
			result = &memberResult{sites: r.Locations, resolved: r.Resolved}
		}
	default:
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, requestCancelled()
	}
	if len(s.unavailable) > 0 || v != nil && v.invalid && s.blobs != nil {
		return nil, versionUnavailable()
	}
	return result, nil
}
