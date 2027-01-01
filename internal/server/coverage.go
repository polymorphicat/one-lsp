package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The input ID depends only on the caller's relative paths and object IDs.
// A matching digest does not say that the caller supplied the whole repo.
func (files blobManifest) identity() string {
	data, _ := json.Marshal(files) // sorted string keys, canonical JSON
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Freeze the evidence in the response. Never attach a mutable session
// counter or infer source authorization from a subsequent status request.
func (s *snapshot) referencesWithCoverage(ctx context.Context, req request, uri string, p params) (any, *rpcError) {
	path := filePath(uri)
	family := language(path)
	accepts := func(other string) bool { return language(other) == family }
	if family == "lexical" {
		accepts = s.syntax.RelatedFiles(path)
	}
	var files, parsed, partial, excluded, failed, pending int
	for candidate, state := range s.manifest.files {
		if !accepts(candidate) {
			continue
		}
		files++
		switch state {
		case protocol.Parsed:
			parsed++
		case protocol.Partial:
			partial++
		case protocol.Excluded:
			excluded++
		case protocol.Failed:
			failed++
		default:
			pending++
		}
	}
	if ctx.Err() != nil {
		return nil, requestCancelled()
	}
	include := p.Context.IncludeDeclaration
	var locations []protocol.Location
	var checks *golang.ReferenceChecks
	resolved := false
	analysis := "notRun"
	reason := ""
	switch family {
	case "go":
		resolved = len(s.goIndex.Definition(uri, p.Position)) > 0
		if resolved {
			checks = &golang.ReferenceChecks{}
			locations = s.goIndex.ReferencesWithChecks(uri, p.Position, include, checks)
		}
		if s.manifest.files[path] == protocol.Parsed || s.manifest.files[path] == protocol.Partial {
			check, _ := s.goIndex.Diagnostics(uri)
			analysis, reason = check.State, check.Reason
		}
	case "lexical":
		members, failure := s.memberLocations(ctx, "textDocument/references", uri, p, nil)
		if failure != nil {
			return nil, failure
		}
		if members != nil {
			resolved, locations = members.resolved, members.sites
			break
		}
		resolved = len(s.syntax.Definition(uri, p.Position)) > 0
		if resolved {
			locations = s.syntax.References(ctx, uri, p.Position, include)
		}
	default:
		resolved = len(s.jvm.Definition(uri, p.Position)) > 0
		if resolved {
			locations = s.jvm.References(uri, p.Position, include)
		}
	}
	if locations == nil {
		locations = []protocol.Location{}
	}
	if !resolved && reason == "" {
		reason = "unresolvedSymbol"
	}
	if checks != nil && reason == "" && (checks.Incomplete+checks.Unavailable+checks.WithErrors > 0) {
		reason = "candidateErrors"
	}
	if excluded > 0 && s.manifest.files[path] == protocol.Excluded {
		reason = "buildConstraints"
	}
	if failed > 0 {
		reason = "readFailed"
	}
	if pending > 0 {
		reason = "notLoaded"
	}
	if ctx.Err() != nil {
		return nil, requestCancelled()
	}
	return map[string]any{
		"locations": locations,
		"coverage": map[string]any{
			"version": 1, "requestId": req.ID, "manifestId": s.manifestID, "revision": s.revision,
			"scope": "suppliedManifest", "repository": "unknown", "manifestEntries": len(s.blobs),
			"family": family, "files": files, "parsed": parsed, "partial": partial, "excluded": excluded, "failed": failed, "pending": pending,
			"symbolResolved": resolved, "typeCheck": analysis, "candidateChecks": checks, "reason": reason,
		},
	}, nil
}
