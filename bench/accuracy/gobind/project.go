// Command gobind independently checks the static declarations of Go uses in
// the pinned Kubernetes sample. It uses go/types and never imports the server.
package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"golang.org/x/mod/modfile"
)

type point struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Character int    `json:"character"`
}

type probe struct {
	Caller, Expected, Site point
	Symbol                 string
}

type finding struct {
	Site     point  `json:"site"`
	Relation string `json:"relation"`
	At       point  `json:"declaration"`
}

type variant int

const (
	regular variant = iota
	internalTest
	externalTest
)

type packageKey struct {
	dir     string
	variant variant
}

// Only retain object bindings for requested positions. Import dependencies
// need signatures but not bodies. Test-only additions get their own package.
type reader struct {
	root      *os.Root
	tokens    *token.FileSet
	sdk       types.Importer
	modules   map[string]string
	packages  map[packageKey]*types.Package
	wanted    map[string]map[int]point
	objects   map[point]types.Object
	locations map[token.Pos]point
}

func (r *reader) module(dir string) error {
	data, err := r.root.ReadFile(path.Join(dir, "go.mod"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	name := modfile.ModulePath(data)
	if name == "" {
		return fmt.Errorf("missing module path under %s", dir)
	}
	if old, ok := r.modules[name]; ok && old != dir {
		return fmt.Errorf("ambiguous module %s", name)
	}
	r.modules[name] = dir
	return nil
}

func (r *reader) importPath(dir string) (string, error) {
	if sub, ok := strings.CutPrefix(dir, "vendor/"); ok {
		return sub, nil
	}
	for d := dir; ; d = path.Dir(d) {
		for name, root := range r.modules {
			if root == d {
				if d == "." {
					return path.Join(name, dir), nil
				}
				return name + strings.TrimPrefix(dir, d), nil
			}
		}
		if d == "." {
			return "", fmt.Errorf("no module for %s", dir)
		}
	}
}

// This snapshot uses go.work members, nested modules and a shared vendor
// tree. The helper deliberately does not select remote versions or run builds.
func (r *reader) Import(name string) (*types.Package, error) {
	if name == "unsafe" {
		return types.Unsafe, nil
	}
	if !fs.ValidPath(name) || name == "." {
		return nil, fmt.Errorf("invalid import %q", name)
	}
	first, _, _ := strings.Cut(name, "/")
	if !strings.Contains(first, ".") {
		return r.sdk.Import(name)
	}
	prefix, dir := "", path.Join("vendor", name)
	for mod, base := range r.modules {
		if len(mod) > len(prefix) && (name == mod || strings.HasPrefix(name, mod+"/")) {
			prefix, dir = mod, path.Join(base, strings.TrimPrefix(name, mod))
		}
	}
	return r.load(packageKey{dir, regular}, name)
}

func (r *reader) load(key packageKey, name string) (*types.Package, error) {
	if p, ok := r.packages[key]; ok {
		if p == nil {
			return nil, fmt.Errorf("import cycle at %s", name)
		}
		return p, nil
	}
	r.packages[key] = nil
	pkg, err := build.Default.ImportDir(filepath.Join(r.root.Name(), key.dir), 0)
	if err != nil {
		return nil, err
	}
	files := slices.Concat(pkg.GoFiles, pkg.CgoFiles)
	switch key.variant {
	case internalTest:
		files = append(files, pkg.TestGoFiles...)
	case externalTest:
		files = pkg.XTestGoFiles
		name += "_test"
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("empty package %s", name)
	}
	var trees []*ast.File
	want := false
	for _, base := range files {
		file := path.Join(key.dir, base)
		src, err := r.root.ReadFile(file)
		if err != nil {
			return nil, err
		}
		tree, err := parser.ParseFile(r.tokens, file, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		trees = append(trees, tree)
		if r.target(file, key.variant) != nil {
			want = true
		}
	}
	cfg := types.Config{Importer: r, IgnoreFuncBodies: !want, DisableUnusedImportCheck: true, FakeImportC: true}
	var info *types.Info
	if want {
		info = &types.Info{Uses: map[*ast.Ident]types.Object{}}
	}
	result, err := cfg.Check(name, r.tokens, trees, info)
	if err != nil {
		return nil, err
	}
	r.packages[key] = result
	if want {
		for id, obj := range info.Uses {
			pos := r.tokens.PositionFor(id.Pos(), false)
			if site, ok := r.target(pos.Filename, key.variant)[pos.Offset]; ok {
				r.objects[site] = obj
			}
		}
	}
	return result, nil
}

func (r *reader) target(name string, v variant) map[int]point {
	if v != regular && !strings.HasSuffix(name, "_test.go") {
		return nil
	}
	return r.wanted[name]
}

func offset(line string, column int) (int, error) {
	for i, c := range line {
		if column == 0 {
			return i, nil
		}
		column -= utf16.RuneLen(c)
	}
	return 0, fmt.Errorf("not a UTF-16 token position")
}

// The same ancestors occur in thousands of files. Check each directory once.
func (r *reader) register(file string, points []point, visited map[string]bool) (variant, error) {
	if !fs.ValidPath(file) || !strings.HasSuffix(file, ".go") {
		return regular, fmt.Errorf("invalid path %q", file)
	}
	for dir := path.Dir(file); dir != "." && !visited[dir]; dir = path.Dir(dir) {
		visited[dir] = true
		if err := r.module(dir); err != nil {
			return regular, err
		}
	}
	raw, err := r.root.ReadFile(file)
	if err != nil {
		return regular, err
	}
	lines := strings.Split(string(raw), "\n")
	starts := make([]int, len(lines))
	for i := 1; i < len(lines); i++ {
		starts[i] = starts[i-1] + len(lines[i-1]) + 1
	}
	r.wanted[file] = make(map[int]point)
	for _, p := range points {
		if p.Line < 0 || p.Line >= len(lines) {
			return regular, fmt.Errorf("invalid line at %v", p)
		}
		col, err := offset(lines[p.Line], p.Character)
		if err != nil {
			return regular, fmt.Errorf("%v: %w", p, err)
		}
		r.wanted[file][starts[p.Line]+col] = p
	}
	if !strings.HasSuffix(file, "_test.go") {
		return regular, nil
	}
	f, err := parser.ParseFile(r.tokens, file, raw, parser.PackageClauseOnly)
	if err != nil {
		return regular, err
	}
	if strings.HasSuffix(f.Name.Name, "_test") {
		return externalTest, nil
	}
	return internalTest, nil
}

func (r *reader) prepare(probes []probe) error {
	data, err := r.root.ReadFile("go.work")
	if err != nil {
		return err
	}
	work, err := modfile.ParseWork("go.work", data, nil)
	if err != nil {
		return err
	}
	for _, w := range work.Use {
		if err := r.module(path.Clean(w.Path)); err != nil {
			return err
		}
	}
	sites := map[string][]point{}
	for _, pr := range probes {
		for _, p := range []point{pr.Caller, pr.Site} {
			sites[p.Path] = append(sites[p.Path], p)
		}
	}
	names := slices.Sorted(maps.Keys(sites))
	var keys []packageKey
	seen := make(map[packageKey]bool)
	visited := make(map[string]bool)
	// Register every body before checking any dependency.
	for _, file := range names {
		v, err := r.register(file, sites[file], visited)
		if err != nil {
			return err
		}
		// A directory may contain only tests. Load its regular package
		// separately only if it is imported or has regular probe sites.
		key := packageKey{path.Dir(file), v}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		name, err := r.importPath(key.dir)
		if err != nil {
			return err
		}
		if _, err = r.load(key, name); err != nil {
			return err
		}
	}
	return nil
}
