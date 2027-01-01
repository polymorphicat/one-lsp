package lexical

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const rustModKey = "\x00rustMod:"

// Resolve from the session's complete manifest, even if the other spelling
// has not been parsed yet. Rust rejects a.rs and a/mod.rs together.
func rustUniqueFile(known func(string) bool, paths ...string) string {
	var found string
	for _, path := range paths {
		if known(path) {
			if found != "" {
				return ""
			}
			found = path
		}
	}
	return found
}

func rustModuleDir(path string) string {
	switch filepath.Base(path) {
	case "main.rs", "lib.rs", "mod.rs":
		return filepath.Dir(path)
	}
	return strings.TrimSuffix(path, ".rs")
}

func rustModuleParent(path string, known func(string) bool) string {
	if base := filepath.Base(path); base == "main.rs" || base == "lib.rs" {
		return ""
	}
	dir := filepath.Dir(rustModuleDir(path))
	return rustUniqueFile(known, dir+".rs", filepath.Join(dir, "mod.rs"),
		filepath.Join(dir, "lib.rs"), filepath.Join(dir, "main.rs"))
}

// Every segment of a conventional module path needs a declaration in its
// parent. The lazy reader may supply those parents but never searches disk.
func (idx *Index) rustModulePath(f *file, spec, root string, known func(string) bool, load func(string)) string {
	parts := strings.SplitN(spec, "::", 65)
	if len(parts) > 64 {
		return ""
	}
	child := func(owner, name string) string {
		if owner == "" || name == "" || strings.ContainsAny(name, "./\\:") {
			return ""
		}
		base := filepath.Join(rustModuleDir(owner), name)
		path := rustUniqueFile(known, base+".rs", filepath.Join(base, "mod.rs"))
		if path == "" {
			return ""
		}
		if idx.files[owner] == nil && load != nil {
			load(owner)
		}
		parent := idx.files[owner]
		if parent == nil {
			return ""
		}
		decl, ok := parent.exports[rustModKey+name]
		if !ok || decl.module != "" {
			return ""
		}
		return path
	}
	owner := protocol.FilePath(f.uri)
	switch parts[0] {
	case "crate":
		parts = parts[1:]
		if base := filepath.Base(owner); base != "lib.rs" && base != "main.rs" {
			for dir := f.dir; ; dir = filepath.Dir(dir) {
				lib, main := filepath.Join(dir, "lib.rs"), filepath.Join(dir, "main.rs")
				if known(lib) || known(main) {
					owner = rustUniqueFile(known, lib, main)
					break
				}
				if dir == root || filepath.Dir(dir) == dir {
					return ""
				}
			}
		}
	case "self":
		parts = parts[1:]
	case "super":
		for len(parts) > 0 && parts[0] == "super" {
			path := rustModuleParent(owner, known)
			if child(path, filepath.Base(rustModuleDir(owner))) != owner {
				return ""
			}
			owner, parts = path, parts[1:]
		}
	default:
		if src := idx.cargoPath(f.dir, parts[0]); src != "" {
			owner = filepath.Join(src, "lib.rs")
			if !known(owner) {
				return ""
			}
			parts = parts[1:]
		}
	}
	for _, part := range parts {
		owner = child(owner, part)
		if owner == "" {
			return ""
		}
	}
	return owner
}
