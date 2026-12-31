package server

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

const compileCommands = "compile_commands.json"

// Only these two inputs are watched. In particular, accepting the conventional
// CMake export below build/ must not make generated sources indexable.
func (w *workspace) compilationRoot(path string) string {
	if filepath.Base(path) != compileCommands || !w.enabled("c") && !w.enabled("cpp") {
		return ""
	}
	root := containingRoot(w.roots, path)
	if dir := filepath.Dir(path); dir == root || dir == filepath.Join(root, "build") {
		return root
	}
	return ""
}

func (w *workspace) commandInput(root string) (string, []byte) {
	for _, dir := range []string{root, filepath.Join(root, "build")} {
		path := filepath.Join(dir, compileCommands)
		if overlay, ok := w.open[fileURI(path)]; ok {
			return dir, []byte(overlay.Text)
		}
		if dir != root {
			// The normal workspace walk does not follow directory symlinks.
			info, err := os.Lstat(dir)
			if err != nil || !info.IsDir() {
				continue
			}
		}
		data, err := readInput(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			// An unreadable higher-priority file must not enable a different
			// lower-priority configuration.
			return dir, []byte{}
		}
		return dir, data
	}
	return root, nil
}

func (m *manifest) applyCompilation(idx *lexical.Index, root, dir string, data []byte, rebuild func(string)) {
	paths, changed := idx.CompilationCommands(root, dir, data)
	if !changed {
		return
	}
	if m != nil {
		// Include directories can change without any change in the source or
		// macro set. The next query must rediscover its dependency graph.
		m.prepared, m.lastSearch = nil, nil
		m.lastC, m.lastCPP = lexical.NativeCompletionCache{}, lexical.NativeCompletionCache{}
	}
	for _, path := range paths {
		rebuild(path)
	}
}

func (w *workspace) refreshCompilation(root string) {
	if w.syntax == nil || !w.enabled("c") && !w.enabled("cpp") {
		return
	}
	dir, data := w.commandInput(root)
	w.manifest.applyCompilation(w.syntax, root, dir, data, func(path string) {
		uri := fileURI(path)
		w.release(uri)
		delete(w.seen, uri)
		w.syntax.Remove(uri)
		w.manifest.mark(path, "")
		if doc, ok := w.open[uri]; ok {
			w.update(doc)
		} else if !w.manifest.lazy() {
			w.reload(uri)
		}
	})
}

// Snapshots take the root database from their own revision and overlays.
// Never discover build directories, symlinks or host paths for a snapshot.
func (s *snapshot) refreshCompilation(data []byte) {
	s.manifest.applyCompilation(s.syntax, s.root, s.root, data, func(path string) {
		rel, err := filepath.Rel(s.root, path)
		if err != nil || !filepath.IsLocal(rel) {
			return
		}
		rel = filepath.ToSlash(rel)
		s.syntax.Remove(fileURI(path))
		s.manifest.mark(path, "")
		if overlay, ok := s.typeOverlays[rel]; ok {
			if err := s.update(rel, []byte(overlay)); err != nil {
				s.manifest.mark(path, protocol.Failed)
			}
		} else if !s.manifest.lazy() {
			s.load(path)
		}
	})
}
