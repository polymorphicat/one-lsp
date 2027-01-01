package server

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A workspace may keep its build scripts under the ignored build directory.
// Consult one explicit import of an open script for this read-only request.
// The transient index never enters the manifest, shared cache or a snapshot.
func (s *session) buildImport(method, uri string, p params) ([]protocol.Location, bool) {
	doc, open := s.open[uri]
	if !open || method != "textDocument/definition" && method != "textDocument/references" {
		return nil, false
	}
	path := filePath(uri)
	spec := s.syntax.ECMAImportAt(path, p.Position)
	if spec == "" {
		return nil, false
	}
	root := containingRoot(s.roots, path)
	build := scriptBuildTree(root, path)
	if build == "" {
		return nil, false
	}
	// Only a leading sequence of ../ components may ascend. Never normalize
	// away a symlink, an excluded component, or a path that leaves this tree.
	base, tail := filepath.Dir(path), strings.TrimPrefix(spec, "./")
	for strings.HasPrefix(tail, "../") && base != build {
		base, tail = filepath.Dir(base), tail[3:]
	}
	empty := []protocol.Location{}
	if !fs.ValidPath(tail) || tail == "." || strings.ContainsAny(tail, "\\:\x00") {
		return empty, true
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return empty, true
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return empty, true
	}
	defer dir.Close()
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) {
		return empty, true
	}
	if _, err := scriptLeaf(dir, path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return empty, true
	}
	one := lexical.New(s.roots...)
	var file fs.FileInfo
	var overlay bool
	one.SetManifest(func(candidate string) bool {
		if containingRoot(s.roots, candidate) != root || scriptBuildTree(root, candidate) != build {
			return false
		}
		info, err := scriptLeaf(dir, candidate)
		_, opened := s.open[fileURI(candidate)]
		if errors.Is(err, fs.ErrNotExist) && !opened {
			return false
		}
		// A forbidden or unavailable first match must not select a different file.
		if s.accepts(candidate) && (err == nil || errors.Is(err, fs.ErrNotExist)) {
			file, overlay = info, opened
		}
		return true
	})
	target := one.ECMAImportResolver(path)(spec)
	one.SetManifest(nil)
	if target == "" || target == path {
		return empty, true
	}
	if overlay {
		// This includes empty or unsaved-only files. Preserve references from
		// other open callers without consulting a stale disk version.
		one = s.syntax
	} else if file == nil {
		return empty, true
	} else {
		one.Attach(s.syntax.DiskFile(uri))
		data, err := readBuildScript(dir, target, file)
		if err != nil || one.Update(fileURI(target), data) != nil {
			return empty, true
		}
	}
	if method == "textDocument/references" {
		return one.References(s.ctx, uri, p.Position, p.Context.IncludeDeclaration), true
	}
	defs := one.Definition(uri, p.Position)
	if len(defs) == 1 {
		view := typeView{syntax: one, read: func(string) []byte { return []byte(doc.Text) }}
		if display, ok := view.tsDisplayDefinition(path, p.Position, defs[0]); ok {
			return tsSites(display), true
		}
	}
	return defs, true
}

func scriptBuildTree(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if root == "" || err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	var build string
	for part := range strings.SplitSeq(filepath.Dir(rel), string(filepath.Separator)) {
		root = filepath.Join(root, part)
		if part == "build" && build == "" {
			build = root
		} else if ignored(strings.ToLower(part)) || strings.HasPrefix(part, ".") {
			return ""
		}
	}
	return build
}

// Check each component before opening. os.Root also prevents an intervening
// rename from redirecting the open outside the selected workspace.
func scriptLeaf(root *os.Root, path string) (fs.FileInfo, error) {
	rel, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, os.ErrInvalid
	}
	dir := ""
	for part := range strings.SplitSeq(filepath.Dir(rel), string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		st, err := root.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			return nil, os.ErrInvalid
		}
	}
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return nil, os.ErrInvalid
	}
	return info, nil
}

func readBuildScript(root *os.Root, path string, before fs.FileInfo) ([]byte, error) {
	rel, err := filepath.Rel(root.Name(), path)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		return nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, before.Size()+1))
	if err != nil || int64(len(data)) != before.Size() {
		return nil, os.ErrInvalid
	}
	return data, nil
}
