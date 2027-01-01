package server

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io/fs"
	"path/filepath"
	"strings"
)

// The client selects a local checkout and enumerates the revision's regular
// files. One LSP never runs Git or searches other worktrees for missing data.
// The digest verifies that a lazily read file is the requested version. A
// matching digest never grants access to a different path.
type blobManifest map[string]string

func (files blobManifest) valid() bool {
	for path, oid := range files {
		if path == "." || !fs.ValidPath(path) || strings.ContainsAny(path, "\\\x00:") || !filepath.IsLocal(filepath.FromSlash(path)) {
			return false
		}
		parts := strings.Split(path, "/")
		for i, part := range parts {
			if strings.EqualFold(part, ".git") || ignored(part) && !(directGoPackage(parts, i) && files.hasModule(path)) {
				return false
			}
		}
		if language(path) == "" && filepath.Base(path) != "go.mod" && filepath.Base(path) != "go.work" && filepath.Base(path) != "Cargo.toml" && !tsConfig(path) && !dartConfig(path) && path != compileCommands {
			return false
		}
		if len(oid) != sha1.Size*2 && len(oid) != sha256.Size*2 {
			return false
		}
		if _, err := hex.DecodeString(oid); err != nil {
			return false
		}
	}
	return true
}

func (files blobManifest) matches(path string, data []byte) bool {
	if files == nil {
		return true
	}
	want := files[path]
	var h hash.Hash
	switch len(want) {
	case sha1.Size * 2:
		h = sha1.New() // Git object identity for traditional repositories.
	case sha256.Size * 2:
		h = sha256.New()
	default:
		return false
	}
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)) == want
}
