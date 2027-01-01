package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rust"
)

// Use only sources from this revision. Do not fall through to another
// checkout, a host SDK or the service user's Cargo cache.
func (s *snapshot) loadRust(ctx context.Context, path string) *rpcError {
	var paths []string
	for file := range s.manifest.files {
		if strings.HasSuffix(file, ".rs") {
			paths = append(paths, file)
		}
	}
	for name := range s.disk {
		if filepath.Base(name) == "Cargo.toml" {
			paths = append(paths, filepath.Join(s.root, filepath.FromSlash(name)))
		}
	}
	v := s.typeView(ctx)
	read := func(file string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data := v.read(file)
		if data == nil {
			return nil, fs.ErrNotExist
		}
		return data, nil
	}
	err := s.rust.LoadSnapshot(s.root, path, paths, read)
	if ctx.Err() == nil && !v.invalid && err == nil {
		return nil
	}
	s.rust.Close()
	if ctx.Err() != nil {
		return requestCancelled()
	}
	if v.invalid && s.blobs != nil {
		return versionUnavailable()
	}
	return &rpcError{-32002, "Rust analysis unavailable"}
}

func (s *snapshot) rustLocations(ctx context.Context, method, path string, p params) (*memberResult, *rpcError) {
	if !rust.Available {
		return nil, nil
	}
	if !s.rust.Contains(path) {
		if failure := s.loadRust(ctx, path); failure != nil {
			return nil, failure
		}
	}
	raw, _ := s.rust.Query(path, rust.Request{
		Method: method, Position: p.Position, IncludeDeclaration: p.Context.IncludeDeclaration,
	})
	var sites []protocol.Location
	if json.Unmarshal(raw, &sites) != nil {
		return nil, &rpcError{-32002, "Rust analysis unavailable"}
	}
	resolved := len(sites) > 0
	if method == "textDocument/references" && !resolved && s.manifestID != "" {
		raw, _ := s.rust.Query(path, rust.Request{Method: "textDocument/definition", Position: p.Position})
		var defs []protocol.Location
		if json.Unmarshal(raw, &defs) != nil {
			return nil, &rpcError{-32002, "Rust analysis unavailable"}
		}
		resolved = len(defs) > 0
	}
	return &memberResult{sites: sites, resolved: resolved}, nil
}
