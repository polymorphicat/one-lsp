package server

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// An output directory can itself be a Go package. Consider only direct .go
// files under a known module. Never descend into generated output trees or
// change the exclusions for any other language.
func goPackageDir(name string) bool {
	return name == "build" || name == "target" || name == "out"
}

func directGoPackage(parts []string, i int) bool {
	return i == len(parts)-2 && goPackageDir(parts[i]) && strings.HasSuffix(parts[i+1], ".go")
}

func (files blobManifest) hasModule(file string) bool {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if _, ok := files[path.Join(dir, "go.mod")]; ok {
			return true
		}
		if dir == "." {
			return false
		}
	}
}

func (w *workspace) recordGoOutput(dir string) bool {
	if w.goOutputs == nil {
		w.goOutputs = make(map[string]bool)
	}
	active := w.goIndex.HasModule(dir)
	if active {
		// A file watcher can report a path the directory walk skipped,
		// including a symlink to an unrelated package.
		root := containingRoot(w.roots, dir)
		rel, err := filepath.Rel(root, dir)
		active = root != "" && err == nil && filepath.IsLocal(rel)
		p := root
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			if !active {
				break
			}
			p = filepath.Join(p, part)
			if info, err := os.Lstat(p); err != nil || !info.IsDir() {
				active = false
				break
			}
		}
	}
	w.goOutputs[dir] = active
	return active
}

func (w *workspace) visitGoPackage(dir string, visit fs.WalkDirFunc) {
	if !w.recordGoOutput(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".go") {
			if visit(filepath.Join(dir, e.Name()), e, nil) != nil {
				return
			}
		}
	}
}

// A watcher can announce the package before its enclosing go.mod. Remember
// just the directory and revisit it on changes to module membership.
func (w *workspace) watchGoPackage(file string) {
	dir := filepath.Dir(file)
	if !goPackageDir(filepath.Base(dir)) || !w.enabled("go") || !w.inScope(filepath.Dir(dir)) {
		return
	}
	w.recordGoOutput(dir)
}

func (w *workspace) refreshGoPackages(config string) {
	if filepath.Base(config) != "go.mod" || w.manifest == nil {
		return
	}
	var removed map[string]bool
	for dir, active := range w.goOutputs {
		if active == w.goIndex.HasModule(dir) {
			continue
		}
		if active {
			if removed == nil {
				removed = make(map[string]bool)
			}
			removed[dir] = true
			w.goOutputs[dir] = false
			continue
		}
		w.visitGoPackage(dir, func(file string, _ fs.DirEntry, _ error) error {
			uri := fileURI(file)
			if d, ok := w.open[uri]; ok {
				w.update(d)
			} else if w.manifest.lazy() {
				w.manifest.discover(file)
			} else {
				w.reload(uri)
			}
			return nil
		})
	}
	if len(removed) != 0 {
		for file := range w.manifest.files {
			if removed[filepath.Dir(file)] && language(file) == "go" && !w.inScope(file) {
				w.manifest.forget(file)
				w.remove(fileURI(file))
			}
		}
	}
}
