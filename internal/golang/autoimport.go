package golang

import (
	"crypto/sha256"
	"go/ast"
	"go/types"
	"iter"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/module"
)

// ImportLoader exposes only directories discovered by the current workspace.
// Load materializes one production package and its forward dependencies.
type ImportLoader struct {
	Directories iter.Seq[string]
	Known       func(dir string) bool
	Load        func(dir string) bool
}

// Limit the number of new packages type-checked for one edit.
const maxAutoImports = 32

func (idx *Index) autoImports(path string, file *ast.File, names map[string][]string, loader *ImportLoader) map[string]*types.Package {
	if idx.isolated || len(names) == 0 || len(names) > maxAutoImports {
		return nil
	}
	delete(names, "C")
	delete(names, "_")
	for _, imp := range file.Imports {
		if imp.Name != nil {
			delete(names, imp.Name.Name)
		}
	}
	from := filepath.Dir(path)
	root := idx.module(from)
	choices := idx.importDirs(from, root, names, loader)
	result := make(map[string]*types.Package)
	for _, name := range slices.Sorted(maps.Keys(choices)) {
		dir := choices[name]
		if dir == "" {
			continue
		}
		local := idx.std[name] != dir
		var imp string
		if local {
			imp = idx.pkgPath(dir)
		} else {
			rel, _ := filepath.Rel(filepath.Join(idx.build.GOROOT, "src"), dir)
			imp = filepath.ToSlash(rel)
		}
		if module.CheckImportPath(imp) != nil || hasImport(file, imp) {
			continue
		}
		if local && !idx.canImportLocal(dir, root, imp, loader) {
			continue
		}
		c := idx.load(dir, imp, "", production)
		if c == nil || c.pkg == nil || c.pkg.Name() != name || c.pkg.Name() == "main" || c.pkg.Path() != imp {
			continue
		}
		if local && (c.reason != "" || c.errors || c.deps[from]) {
			continue
		}
		if !slices.ContainsFunc(names[name], func(symbol string) bool { return c.pkg.Scope().Lookup(symbol) == nil }) {
			result[name] = c.pkg
		}
	}
	return result
}

// Match the directory basename before reading a file. Never guess across a
// module boundary, infer an alias, or pick a winner by directory order.
func (idx *Index) importDirs(from, root string, names map[string][]string, loader *ImportLoader) map[string]string {
	indexed := maps.Keys(idx.dirs)
	if loader != nil {
		indexed = loader.Directories
	}
	choices := make(map[string]string)
	for name := range names {
		if dir, exists := idx.stdDir(name); exists {
			choices[name] = dir
		}
	}
	if root == "" || len(idx.invalidConfig) != 0 || idx.workspaceProblem(idx.work(root)) != "" {
		return choices
	}
	for dir := range indexed {
		name := filepath.Base(dir)
		if _, needed := names[name]; !needed || dir == from || idx.module(dir) != root {
			continue
		}
		if !importableDir(from, dir, root) || loader != nil && !loader.Known(dir) {
			continue
		}
		if _, seen := choices[name]; seen {
			choices[name] = ""
		} else {
			choices[name] = dir
		}
	}
	return choices
}

func hasImport(file *ast.File, path string) bool {
	for _, spec := range file.Imports {
		if imp, _ := strconv.Unquote(spec.Path.Value); imp == path {
			return true
		}
	}
	return false
}

func importableDir(from, dir, root string) bool {
	for d := dir; d != root; d = filepath.Dir(d) {
		name := filepath.Base(d)
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return false
		}
		switch name {
		case "testdata", "vendor":
			return false
		case "internal":
			if !under(filepath.Dir(d), from) {
				return false
			}
		}
	}
	return true
}

func (idx *Index) canImportLocal(dir, root, imp string, loader *ImportLoader) bool {
	if loader != nil && (idx.resolveWith(root, imp, loader.Known) != dir || !loader.Load(dir)) {
		return false
	}
	if idx.resolve(root, imp) != dir {
		return false
	}
	for _, src := range idx.dirs[dir] {
		if src.variant == production && sha256.Sum256(src.read()) != src.digest {
			return false
		}
	}
	return true
}
