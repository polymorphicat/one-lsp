package golang

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

func under(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
func hasPrefix(path, base string) bool {
	return base != "" && strings.HasPrefix(path, base) && (len(path) == len(base) || path[len(base)] == '/')
}
func relative(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}
func (idx *Index) module(dir string) string {
	// Visit ancestors before unrelated modules. Windows retains the
	// volume-aware, case-insensitive filepath.Rel check below.
	if filepath.Separator == '/' && filepath.IsAbs(dir) {
		for d := filepath.Clean(dir); ; {
			if idx.mods[d] != nil {
				return d
			}
			if d == "/" {
				return ""
			}
			d = d[:max(1, strings.LastIndexByte(d, '/'))]
		}
	}
	var best string
	for path := range idx.mods {
		if len(path) > len(best) && under(path, dir) {
			best = path
		}
	}
	return best
}

// HasModule only considers module files already supplied to this index.
func (idx *Index) HasModule(dir string) bool { return idx.module(dir) != "" }

func (idx *Index) pkgPath(dir string) string {
	root := idx.module(dir)
	if root == "" {
		return filepath.ToSlash(dir)
	}
	rel, _ := filepath.Rel(root, dir)
	name := idx.mods[root].Module.Mod.Path
	if rel != "." {
		name += "/" + filepath.ToSlash(rel)
	}
	return name
}
func (idx *Index) work(root string) (string, *modfile.WorkFile) {
	if plan := idx.modulePlan(root); plan != nil {
		return plan.dir, plan.file
	}
	return "", nil
}

// Missing go.work members may supply a different requirement or replace.
// Do not infer a dependency version from the remaining members alone.
func (idx *Index) workspaceProblem(dir string, w *modfile.WorkFile) string {
	if w == nil {
		if p := idx.options.GoWork; p != "" && p != "auto" && p != "off" {
			return "missingWorkspace"
		}
		return ""
	}
	for _, u := range w.Use {
		if idx.mods[relative(dir, u.Path)] == nil {
			return "missingWorkspaceMember"
		}
	}
	return ""
}
func (idx *Index) cached(m module.Version, tail string) string {
	if idx.cache == "" || m.Version == "" {
		return ""
	}
	path, e := module.EscapePath(m.Path)
	ver, v := module.EscapeVersion(m.Version)
	if e != nil || v != nil {
		return ""
	}
	return filepath.Join(idx.cache, path+"@"+ver, tail)
}

// Only local replacements inside indexed roots are eligible. Never let a
// go.mod, go.work or an import string request reads at arbitrary host paths.
func (idx *Index) resolve(root, path string) string {
	return idx.resolveWith(root, path, func(dir string) bool { return len(idx.dirs[dir]) > 0 })
}

type importResolver func(root, path string) string

// A reference query can visit the same import from hundreds of files.
// Only reuse resolutions within one query, so edits need no extra eviction.
func (idx *Index) queryResolver() importResolver {
	return memoResolver(idx.resolve)
}

func memoResolver(resolve importResolver) importResolver {
	dirs := make(map[[2]string]string)
	return func(root, path string) string {
		key := [2]string{root, path}
		if dir, ok := dirs[key]; ok {
			return dir
		}
		dir := resolve(root, path)
		dirs[key] = dir
		return dir
	}
}

// LocalImports uses the same module, workspace, vendor and replace precedence
// as go/types. A directory in the input manifest may not be parsed yet.
// Never return an SDK, module cache or replacement outside that manifest.
func (idx *Index) LocalImports(dir string, tests bool, known func(string) bool) []string {
	root := idx.module(dir)
	var dirs []string
	seen := make(map[string]bool)
	for _, f := range idx.dirs[dir] {
		if !tests && f.variant != production {
			continue
		}
		for _, path := range f.imports {
			if seen[path] {
				continue
			}
			seen[path] = true
			idx.resolveWith(root, path, func(dir string) bool {
				if !known(dir) {
					return false
				}
				dirs = append(dirs, dir)
				return true
			})
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

func (idx *Index) resolveWith(root, path string, known func(string) bool) string {
	if module.CheckImportPath(path) != nil {
		return ""
	}
	if idx.build.GOROOT != "" && !strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
		dir := filepath.Join(idx.build.GOROOT, "src", path)
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
	}
	m := idx.mods[root]
	if m == nil {
		return ""
	}
	plan := idx.modulePlan(root)
	var work string
	var w *modfile.WorkFile
	if plan != nil {
		work, w = plan.dir, plan.file
	}
	// A directory prefix alone is not a package. Collect distinct providers
	// before accepting one, including workspace members and local replacements.
	var found string
	ambiguous := false
	offer := func(dir string) {
		if dir == "" {
			return
		}
		if found != "" && found != dir {
			ambiguous = true
		}
		found = dir
	}
	memberPaths := map[string]bool{}
	member := func(base string) {
		dep := idx.mods[base]
		if dep == nil || !hasPrefix(path, dep.Module.Mod.Path) {
			return
		}
		sub := filepath.Join(base, strings.TrimPrefix(path, dep.Module.Mod.Path))
		memberPaths[dep.Module.Mod.Path] = true
		if idx.module(sub) == base && known(sub) {
			offer(sub)
		}
	}
	member(root)
	if w != nil {
		for _, base := range plan.members {
			member(base)
		}
	}
	if ambiguous {
		return ""
	}
	if plan != nil && plan.missing || plan == nil && idx.workspaceProblem("", nil) != "" {
		return found
	}
	vendor := root
	if w != nil {
		vendor = work
	}
	if idx.options.Mod != "mod" && idx.options.Mod != "readonly" {
		if dir := filepath.Join(vendor, "vendor", path); known(dir) {
			if found != "" {
				return found
			}
			return dir
		}
		if idx.options.Mod == "vendor" {
			return found
		}
	}
	// Workspaces select one version per module across all active requirements.
	// This is the direct, offline portion of MVS, not a transitive download.
	var want module.Version
	consider := func(dep *modfile.File) {
		if dep == nil {
			return
		}
		for _, r := range dep.Require {
			if hasPrefix(path, r.Mod.Path) && (len(r.Mod.Path) > len(want.Path) || r.Mod.Path == want.Path && semver.Compare(r.Mod.Version, want.Version) > 0) {
				want = r.Mod
			}
		}
	}
	if plan == nil {
		consider(m)
	} else if plan.versions != nil {
		want = plan.requirement(path)
	} else {
		for _, base := range plan.members {
			consider(idx.mods[base])
		}
	}
	replace := func(dir string, list []*modfile.Replace) bool {
		var best *modfile.Replace
		for _, r := range list {
			if memberPaths[r.Old.Path] || !hasPrefix(path, r.Old.Path) || r.Old.Version != "" && r.Old != want {
				continue
			}
			if best == nil || len(r.Old.Path) > len(best.Old.Path) || r.Old.Path == best.Old.Path && r.Old.Version != "" {
				best = r
			}
		}
		if best == nil {
			return false
		}
		tail := strings.TrimPrefix(path, best.Old.Path)
		if best.New.Version != "" {
			if found == "" {
				offer(idx.cached(best.New, tail))
			}
		} else {
			sub := filepath.Join(relative(dir, best.New.Path), tail)
			if known(sub) {
				offer(sub)
			}
		}
		return true
	}
	replaced := w != nil && replace(work, w.Replace)
	if !replaced {
		if w != nil {
			for _, base := range plan.members {
				if dep := idx.mods[base]; dep != nil && replace(base, dep.Replace) {
					replaced = true
				}
			}
		} else {
			replaced = replace(root, m.Replace)
		}
	}
	if ambiguous {
		return ""
	}
	if found == "" && !replaced && want.Path != "" && !memberPaths[want.Path] {
		return idx.cached(want, strings.TrimPrefix(path, want.Path))
	}
	return found
}

type importer struct {
	idx  *Index
	root string
	from string
	unit *checked
}

// The innermost internal directory restricts the import. Modules use
// package paths even across go.work members and replacements. Toolchain
// packages instead require the importer to live in the same source tree.
func (idx *Index) allowsInternal(path, dir, from, fromDir string) bool {
	if !strings.Contains(path, "internal") {
		return true
	}
	n := strings.LastIndex("/"+path+"/", "/internal/")
	if n < 0 {
		return true
	}
	parent := strings.TrimSuffix(path[:n], "/")
	if goroot := idx.build.GOROOT; goroot != "" {
		src := filepath.Join(goroot, "src")
		if dir == filepath.Join(src, path) {
			return under(filepath.Join(src, parent), fromDir)
		}
	}
	return parent == "" || hasPrefix(from, parent)
}

func (i importer) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	dir := i.idx.resolveWith(i.root, path, func(candidate string) bool {
		// An absent vendor or local replacement can later appear and take
		// precedence. Remember the lookup so installing it evicts this check.
		i.unit.deps[candidate] = true
		return len(i.idx.dirs[candidate]) > 0
	})
	if dir != "" && (!i.idx.isolated || len(i.idx.dirs[dir]) > 0) {
		i.unit.deps[dir] = true
		if !i.idx.allowsInternal(path, dir, i.from, i.unit.dir) {
			return nil, fmt.Errorf("use of internal package %s not allowed", path)
		}
		if len(i.idx.dirs[dir]) == 0 && i.idx.module(dir) == "" {
			i.idx.external[dir] = imported{path, i.root}
		}
		if c := i.idx.load(dir, path, i.root, production); c != nil && c.pkg != nil {
			if c.pkg.Name() == "main" && dir != i.unit.dir {
				return nil, fmt.Errorf("import %q is a program, not an importable package", path)
			}
			if c.reason != "" || c.errors {
				i.unit.incomplete("dependencyErrors")
			}
			return c.pkg, nil
		}
	}
	return nil, fmt.Errorf("Go package %q unavailable offline", path)
}
