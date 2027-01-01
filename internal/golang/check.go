package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

type binding struct {
	span       protocol.Range
	obj        types.Object
	decl, call bool
}

type unit struct {
	// Preserve declaration identity in refs, keeping a separate signature
	// only for generic instantiations and explicit method expressions.
	signatures map[protocol.Position]*types.Signature
	// Embedded interfaces can expose a method declared by a weaker interface.
	// Keep the selector's contract separately from the declaration identity.
	receivers map[protocol.Position]types.Type
	owner     *types.Package
	problems  []protocol.Diagnostic
	file      *token.File
	cols      corrections
	refs      []binding
	imports   []importSite
}

func (u *unit) recordSignature(pos protocol.Position, t types.Type) {
	if sig, ok := t.(*types.Signature); ok {
		if u.signatures == nil {
			u.signatures = make(map[protocol.Position]*types.Signature)
		}
		u.signatures[pos] = sig
	}
}

func (u *unit) recordSelection(id *ast.Ident, sel *types.Selection) {
	if sel == nil || sel.Kind() == types.FieldVal {
		return
	}
	if sel.Kind() == types.MethodExpr {
		// T.M takes an explicit T even when M is promoted.
		u.recordSignature(u.cols.position(u.file, id.Pos()), sel.Type())
	}
	if _, ok := sel.Recv().Underlying().(*types.Interface); !ok {
		return
	}
	fn, ok := sel.Obj().(*types.Func)
	if !ok || fn.Signature().Recv() == nil || types.Identical(fn.Signature().Recv().Type(), sel.Recv()) {
		return
	}
	if u.receivers == nil {
		u.receivers = make(map[protocol.Position]types.Type)
	}
	u.receivers[u.cols.position(u.file, id.Pos())] = sel.Recv()
}

type importSite struct {
	span   protocol.Range
	target protocol.Location
}
type checked struct {
	reason string
	errors bool
	pkg    *types.Package
	decl   protocol.Location
	dir    string
	files  map[string]*unit
	deps   map[string]bool
}

func checkKey(dir string, v variant) string {
	switch v {
	case internalTest:
		return dir + "\x00internal-test"
	case externalTest:
		return dir + "\x00external-test"
	}
	return dir
}

// Include unresolved lookup directories. A new vendor package can change an
// import even if the previous check used a completely different directory.
func (idx *Index) rememberCheck(key string, c *checked) {
	idx.packages[key] = c
	idx.checkedBytes += c.estimate()
	for dep := range c.deps {
		if idx.importers[dep] == nil {
			idx.importers[dep] = make(map[string]struct{})
		}
		idx.importers[dep][key] = struct{}{}
	}
}

func (idx *Index) dropCheck(key string) {
	c := idx.packages[key]
	if c == nil {
		return
	}
	for d := range c.deps {
		users := idx.importers[d]
		delete(users, key)
		if len(users) == 0 {
			delete(idx.importers, d)
		}
	}
	for _, u := range c.files {
		idx.fset.RemoveFile(u.file)
	}
	idx.checkedBytes -= c.estimate()
	delete(idx.packages, key)
}

func (idx *Index) invalidate(dir string, testsOnly bool) {
	idx.reverse = dependentsGraph{}
	idx.callers = nil
	if len(idx.packages) == 0 {
		return
	}
	// A test file in an existing directory cannot change the package
	// imported by other directories. The first/last file changes lookup.
	if testsOnly {
		idx.dropCheck(checkKey(dir, internalTest))
		idx.dropCheck(checkKey(dir, externalTest))
		return
	}
	pending := []string{dir}
	for len(pending) > 0 {
		d := pending[0]
		pending = pending[1:]
		idx.dropCheck(d)
		idx.dropCheck(checkKey(d, internalTest))
		idx.dropCheck(checkKey(d, externalTest))
		for key := range idx.importers[d] {
			// Other packages never import a test variant. A test-only
			// dependency ends here, without evicting production callers.
			if key != idx.packages[key].dir {
				idx.dropCheck(key)
				continue
			}
			pending = append(pending, key)
		}
		delete(idx.importers, d)
	}
}

// Imported toolchain and module-cache packages only need declarations.
// Prune imports used solely by function bodies before go/types follows them.
func trim(f *ast.File) {
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			fn.Body = nil
		}
	}
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	for _, d := range f.Decls {
		if block, ok := d.(*ast.GenDecl); ok && block.Tok == token.IMPORT {
			block.Specs = slices.DeleteFunc(block.Specs, func(spec ast.Spec) bool {
				imp := spec.(*ast.ImportSpec)
				p, _ := strconv.Unquote(imp.Path.Value)
				name := filepath.Base(p)
				// Third-party package names can differ from the path's last segment.
				if imp.Name != nil {
					name = imp.Name.Name
				} else if strings.Contains(strings.SplitN(p, "/", 2)[0], ".") {
					return false
				}
				return name != "." && name != "C" && !used[name]
			})
		}
	}
	// GenDecl.End requires a specification for unparenthesized imports.
	f.Decls = slices.DeleteFunc(f.Decls, func(d ast.Decl) bool {
		g, ok := d.(*ast.GenDecl)
		return ok && g.Tok == token.IMPORT && len(g.Specs) == 0
	})
	f.Imports = nil
	for _, d := range f.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
			for _, spec := range g.Specs {
				f.Imports = append(f.Imports, spec.(*ast.ImportSpec))
			}
		}
	}
}
func (idx *Index) parsePackage(c *checked, v variant, override string, data []byte) []*ast.File {
	var paths []string
	local := idx.dirs[c.dir]
	_, dependency := idx.external[c.dir]
	// Opening one library file must not hide the rest of its package.
	for path, s := range local {
		if s.variant == v || (v == internalTest && s.variant == production) {
			paths = append(paths, path)
		}
	}
	if !idx.isolated && (len(local) == 0 || dependency) && v != externalTest {
		entries, _ := os.ReadDir(c.dir)
		for _, e := range entries {
			name := e.Name()
			if e.Type().IsRegular() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				path := filepath.Join(c.dir, name)
				if local[path] == nil && idx.matches(path, nil) {
					paths = append(paths, path)
				}
			}
		}
	}
	sort.Strings(paths)
	var files []*ast.File
	for _, path := range paths {
		var src []byte
		switch {
		case path == override:
			src = data
		case local[path] != nil:
			src = local[path].read()
		default:
			src = readFile(path)
		}
		if len(src) == 0 {
			continue
		}
		file, parseErr := parser.ParseFile(idx.fset, path, src, parseMode)
		if file == nil {
			continue
		}
		tf := idx.fset.File(file.Pos())
		if tf == nil {
			continue
		}
		if file.Name.Name == "" || (len(files) > 0 && files[0].Name.Name != file.Name.Name) {
			idx.fset.RemoveFile(tf)
			c.incomplete("mixedPackage")
			continue
		}
		// In-package tests can see unexported production declarations, but
		// production imports must never expose test-only symbols or dependencies.
		// The temporary completion check only needs sibling declarations.
		if local[path] == nil || (v == internalTest && local[path].variant == production) || (override != "" && path != override) {
			trim(file)
		}
		u := &unit{file: tf, cols: columns(src)}
		c.files[path] = u
		if local[path] != nil && parseErr != nil {
			u.problems = parseProblems(parseErr, tf, u.cols, src)
			c.incomplete("syntax")
		}
		if local[path] != nil && slices.Contains(local[path].imports, "C") {
			c.incomplete("cgo")
		}
		files = append(files, file)
	}
	return files
}
func (idx *Index) config(root, from string, c *checked) types.Config {
	cfg := types.Config{Importer: importer{idx, root, from, c}, FakeImportC: true, IgnoreFuncBodies: len(idx.dirs[c.dir]) == 0, Error: func(error) {}}
	if m := idx.mods[idx.module(c.dir)]; m != nil && m.Go != nil {
		cfg.GoVersion = "go" + m.Go.Version
	}
	return cfg
}

// Reuse the package identities returned by the importer. Resolving every
// import again repeats go.work and replacement lookups for each file.
func (idx *Index) importLocations(c *checked) map[*types.Package]protocol.Location {
	locations := make(map[*types.Package]protocol.Location, len(c.deps))
	for dir := range c.deps {
		dep := idx.packages[dir]
		if dep != nil && dep.pkg != nil && dep.decl.URI != "" {
			locations[dep.pkg] = dep.decl
		}
	}
	return locations
}

func (u *unit) bindImports(file *ast.File, info *types.Info, locations map[*types.Package]protocol.Location) {
	for _, spec := range file.Imports {
		pkg := info.PkgNameOf(spec)
		if pkg == nil {
			continue
		}
		if loc, ok := locations[pkg.Imported()]; ok {
			u.imports = append(u.imports, importSite{u.cols.span(u.file, spec.Path), loc})
		}
	}
}

func (idx *Index) load(dir, path, root string, v variant) *checked {
	key := checkKey(dir, v)
	if c := idx.packages[key]; c != nil {
		return c
	}
	// A deleted or excluded workspace file must not reappear via the
	// external source importer, even if a watcher beat the filesystem.
	if len(idx.dirs[dir]) == 0 && idx.module(dir) != "" {
		return nil
	}
	if idx.loading[key] || len(idx.loading) > 128 {
		return nil
	}
	idx.loading[key] = true
	defer delete(idx.loading, key)
	c := &checked{dir: dir, files: map[string]*unit{}, deps: map[string]bool{}}
	files := idx.parsePackage(c, v, "", nil)
	if len(files) == 0 {
		return nil
	}
	local := len(idx.dirs[dir]) > 0
	if dep, ok := idx.external[dir]; ok {
		path, root = dep.path, dep.root
	} else if local {
		root = idx.module(dir)
	}
	cfg := idx.config(root, path, c)
	if v == externalTest {
		path += "_test"
	}
	info := types.Info{Defs: map[*ast.Ident]types.Object{}}
	if local {
		info.Uses = map[*ast.Ident]types.Object{}
		info.Instances = map[*ast.Ident]types.Instance{}
		info.Selections = map[*ast.SelectorExpr]*types.Selection{}
		info.Implicits = map[ast.Node]types.Object{}
	}
	if local {
		cfg.Error = idx.collect(c)
		if len(idx.invalidConfig) > 0 {
			c.incomplete("invalidBuildConfig")
		}
		if problem := idx.workspaceProblem(idx.work(root)); problem != "" {
			c.incomplete(problem)
		}
	}
	var checkErr error
	c.pkg, checkErr = cfg.Check(path, idx.fset, files, &info)
	if checkErr != nil && local {
		c.errors = true
	}
	// parsePackage orders files and filters build tags and test variants.
	// Record a deterministic package clause, preferring its documentation.
	for _, file := range files {
		tf := idx.fset.File(file.Name.Pos())
		if tf != nil && (c.decl.URI == "" || filepath.Base(tf.Name()) == "doc.go") {
			c.decl = protocol.Location{URI: protocol.FileURI(tf.Name()), Range: c.files[tf.Name()].cols.span(tf, file.Name)}
		}
	}
	calls := map[*ast.Ident]bool{}
	if local {
		locations := idx.importLocations(c)
		for _, file := range files {
			u := c.files[idx.fset.File(file.Pos()).Name()]
			u.owner = c.pkg
			u.bindImports(file, &info, locations)
			ast.Inspect(file, func(n ast.Node) bool {
				switch expr := n.(type) {
				case *ast.CallExpr:
					calls[baseName(expr.Fun)] = true
				case *ast.SelectorExpr:
					u.recordSelection(expr.Sel, info.Selections[expr])
				}
				return true
			})
		}
	}
	add := func(id *ast.Ident, obj types.Object, decl bool) {
		if obj == nil || id.Name == "_" || (!local && (!obj.Exported() || obj.Parent() != nil && obj.Parent() != c.pkg.Scope())) {
			return
		}
		tf := idx.fset.File(id.Pos())
		if tf == nil {
			return
		}
		u := c.files[tf.Name()]
		src := idx.files[tf.Name()]
		if u != nil && (v != internalTest || (src != nil && src.variant == internalTest)) {
			span := u.cols.span(tf, id)
			u.refs = append(u.refs, binding{span, obj, decl, calls[id]})
			u.recordSignature(span.Start, info.Instances[id].Type)
		}
	}
	for id, obj := range info.Defs {
		add(id, obj, true)
	}
	for id, obj := range info.Uses {
		add(id, obj, false)
	}
	for _, u := range c.files {
		slices.SortFunc(u.refs, func(a, b binding) int {
			if cmp := protocol.Compare(a.span.Start, b.span.Start); cmp != 0 {
				return cmp
			}
			// Embedded fields are both a declaration and a use at one offset.
			// Keep the type reference first regardless of Go map iteration order.
			if a.decl == b.decl {
				return 0
			}
			if a.decl {
				return 1
			}
			return -1
		})
	}
	idx.rememberCheck(key, c)
	return c
}
func (idx *Index) checkedFile(path string) *unit {
	dir := filepath.Dir(path)
	if s := idx.files[path]; s != nil {
		if c := idx.load(dir, idx.pkgPath(dir), idx.module(dir), s.variant); c != nil {
			return c.files[path]
		}
	} else if c := idx.packages[dir]; c != nil {
		return c.files[path]
	}
	return nil
}

func (u *unit) qualify(p *types.Package) string {
	if p == u.owner {
		return ""
	}
	return p.Name()
}

func (u *unit) typeOf(b *binding) types.Type {
	if sig := u.signatures[b.span.Start]; sig != nil {
		return sig
	}
	return b.obj.Type()
}

func (idx *Index) at(uri string, p protocol.Position) *binding {
	return idx.checkedFile(protocol.FilePath(uri)).at(p)
}
func (u *unit) at(p protocol.Position) *binding {
	if u == nil {
		return nil
	}
	i := sort.Search(len(u.refs), func(i int) bool { return protocol.Compare(u.refs[i].span.End, p) >= 0 })
	if i < len(u.refs) && protocol.Compare(u.refs[i].span.Start, p) <= 0 {
		return &u.refs[i]
	}
	return nil
}
func (idx *Index) location(obj types.Object) protocol.Location {
	if obj == nil || !obj.Pos().IsValid() {
		return protocol.Location{}
	}
	tf := idx.fset.File(obj.Pos())
	if tf == nil {
		return protocol.Location{}
	}
	path := tf.Name()
	u := idx.checkedFile(path)
	if u == nil {
		return protocol.Location{}
	}
	p := u.cols.position(tf, obj.Pos())
	end := p
	end.Character += uint32(len(utf16.Encode([]rune(obj.Name()))))
	return protocol.Location{URI: protocol.FileURI(path), Range: protocol.Range{Start: p, End: end}}
}
