package golang

import (
	"bytes"
	"crypto/sha256"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A qualified reference to a package-level function depends on the file's
// import binding and the exporting package. It does not require checking all
// the other imports of the caller. Ambiguous selectors still use go/types.
type selectorFile struct {
	file *ast.File
	tf   *token.File
	cols corrections
}

func (s *source) selectorSource() []byte {
	data := s.read()
	if sha256.Sum256(data) != s.digest {
		return nil
	}
	return data
}

func parseSelectors(s *source, data []byte) *selectorFile {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, s.path, data, parseMode)
	if err != nil {
		return nil
	}
	return &selectorFile{f, fs.File(f.Pos()), columns(data)}
}

// Match only a direct import selector. When a possible local binding
// encloses a hit, defer the whole file to go/types. Names used in sibling
// blocks (e.g. a range variable) cannot shadow this selector.
func (f *selectorFile) selectors(alias, name string) ([]*ast.Ident, bool) {
	var hits []*ast.Ident
	var uncertain []ast.Node
	ast.PreorderStack(f.file, nil, func(n ast.Node, stack []ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && id.Name == alias {
				if n.Sel.Name == name {
					hits = append(hits, n.Sel)
				}
				return false
			}
		case *ast.Ident:
			if n != f.file.Name && n.Name == alias {
				if scope := shadowScope(stack); scope != nil {
					uncertain = append(uncertain, scope)
				}
			}
		}
		return true
	})
	// Direct selectors are disjoint and visited in source order.
	for _, scope := range uncertain {
		i := sort.Search(len(hits), func(i int) bool { return hits[i].Pos() >= scope.Pos() })
		if i < len(hits) && hits[i].Pos() < scope.End() {
			return nil, false
		}
	}
	return hits, true
}

// Member names, struct fields and literal keys never introduce locals.
// Include the entire enclosing block for parameters and local declarations,
// even when the name is only introduced part way through the block.
func shadowScope(stack []ast.Node) ast.Node {
	switch stack[len(stack)-1].(type) {
	case *ast.SelectorExpr, *ast.KeyValueExpr:
		return nil
	case *ast.Field:
		// StructType -> FieldList -> Field -> Ident
		if len(stack) >= 3 {
			if _, field := stack[len(stack)-3].(*ast.StructType); field {
				return nil
			}
		}
	}
	for _, parent := range slices.Backward(stack) {
		switch parent.(type) {
		case *ast.BlockStmt, *ast.RangeStmt, *ast.ForStmt, *ast.IfStmt, *ast.SwitchStmt,
			*ast.TypeSwitchStmt, *ast.CaseClause, *ast.CommClause, *ast.FuncLit, *ast.FuncDecl:
			return parent
		}
	}
	// The package name and imports were skipped, so the first child
	// of the file is a top-level declaration (e.g. a function type).
	return stack[1]
}

func (idx *Index) alreadyChecked(src *source) bool {
	return idx.packages[checkKey(filepath.Dir(src.path), src.variant)] != nil
}

// The import path can end in a version or differ from the package name.
// The file outline records the package as the first part of each owner.
func (idx *Index) declaredName(dir string) string {
	if c := idx.packages[dir]; c != nil && c.pkg != nil {
		return c.pkg.Name()
	}
	var name string
	for _, src := range idx.dirs[dir] {
		if src.variant != production || len(src.outline) == 0 {
			continue
		}
		pkg, _, _ := strings.Cut(src.outline[0].Detail, ".")
		if name != "" && name != pkg {
			return "" // mixed package, no reliable implicit import name
		}
		name = pkg
	}
	return name
}

// Only unambiguous file-local bindings can bypass the caller's type check.
func (idx *Index) selectorImports(dir string, file *ast.File, resolve importResolver) (map[string]string, bool) {
	root, from := idx.module(dir), idx.pkgPath(dir)
	imports := make(map[string]string)
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, false
		}
		target := resolve(root, path)
		name := idx.declaredName(target)
		// An explicit alias cannot make a command package importable or
		// bypass internal visibility. Let the importer handle same-directory
		// imports too, since only external tests can import their own package.
		if target == dir || name == "main" || !idx.allowsInternal(path, target, from, dir) {
			return nil, false
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == "_" || name == "" {
			continue
		}
		if _, duplicate := imports[name]; duplicate || name == "." {
			return nil, false
		}
		imports[name] = target
	}
	return imports, true
}

func (f *selectorFile) selection(at protocol.Position) (alias, name string) {
	ast.Inspect(f.file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if ok && sel.Sel.IsExported() && f.cols.span(f.tf, sel.Sel).Contains(at) {
			if id, ok := sel.X.(*ast.Ident); ok {
				alias, name = id.Name, sel.Sel.Name
			}
		}
		return name == ""
	})
	return alias, name
}

func (idx *Index) importedFunction(uri string, at protocol.Position) *types.Func {
	path := protocol.FilePath(uri)
	src := idx.files[path]
	if src == nil || idx.alreadyChecked(src) || len(src.imports) == 0 {
		return nil
	}
	dir, name := idx.selectedImport(src, at, idx.resolve)
	if dir == "" {
		return nil
	}
	return idx.exportedFunction(dir, name)
}

func (idx *Index) selectedImport(src *source, at protocol.Position, resolve importResolver) (string, string) {
	data := src.selectorSource()
	if data == nil {
		return "", ""
	}
	f := parseSelectors(src, data)
	if f == nil {
		return "", ""
	}
	alias, name := f.selection(at)
	if name == "" {
		return "", ""
	}
	if _, safe := f.selectors(alias, name); !safe {
		return "", ""
	}
	imports, ok := idx.selectorImports(filepath.Dir(src.path), f.file, resolve)
	if !ok || imports[alias] == "" {
		return "", ""
	}
	return imports[alias], name
}

func (idx *Index) functionOutline(dir, name string) *protocol.CallItem {
	var target *protocol.CallItem
	for _, src := range idx.dirs[dir] {
		if src.variant != production {
			continue
		}
		for i, sym := range src.outline {
			if sym.Kind != 12 || sym.Name != name {
				continue
			}
			if target != nil {
				return nil
			}
			target = &src.outline[i]
		}
	}
	return target
}

// An outline is only a candidate. Verify the actual declaration with go/types.
func (idx *Index) exportedFunction(dir, name string) *types.Func {
	target := idx.functionOutline(dir, name)
	if target == nil {
		return nil
	}
	b := idx.at(target.URI, target.Selection.Start)
	if b == nil || !b.decl {
		return nil
	}
	fn, _ := b.obj.(*types.Func)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Scope().Lookup(name) != fn {
		return nil
	}
	return fn
}

// Only exported package functions require a direct import at every outside
// use. Methods and fields may arrive through embedding in another package.
func (idx *Index) functionDir(obj types.Object) string {
	fn, ok := obj.(*types.Func)
	if !ok || !fn.Exported() || fn.Pkg() == nil || fn.Pkg().Scope().Lookup(fn.Name()) != fn {
		return ""
	}
	file := idx.fset.File(fn.Pos())
	if file == nil {
		return ""
	}
	src := idx.files[file.Name()]
	if src == nil || src.variant != production {
		return ""
	}
	return filepath.Dir(src.path)
}

func (idx *Index) qualifiedUses(src *source, target, name string, resolve importResolver) ([]protocol.Location, bool) {
	dir := filepath.Dir(src.path)
	if dir == target || idx.alreadyChecked(src) {
		return nil, false
	}
	// A membership hit may be a collision. Only rule it out against the
	// indexed bytes. An editor or snapshot overlay takes priority over disk.
	data := src.selectorSource()
	if data == nil {
		return nil, false
	}
	if c := idx.callers; c != nil && c.target == target && c.name == name {
		if hits, ok := c.hits[src]; ok {
			return hits, true
		}
	}
	if !bytes.Contains(data, []byte(name)) {
		return nil, true
	}
	// A common identifier can occur in many unrelated packages. Skip
	// those files before parsing their bodies, even if they use dot imports.
	root := idx.module(dir)
	if !slices.ContainsFunc(src.imports, func(path string) bool { return resolve(root, path) == target }) {
		return nil, true
	}
	f := parseSelectors(src, data)
	if f == nil {
		return nil, false
	}
	imports, ok := idx.selectorImports(dir, f.file, resolve)
	if !ok {
		return nil, false
	}
	var out []protocol.Location
	uri := protocol.FileURI(src.path)
	for alias, imported := range imports {
		if imported != target {
			continue
		}
		uses, safe := f.selectors(alias, name)
		if !safe {
			return nil, false
		}
		for _, id := range uses {
			out = append(out, protocol.Location{URI: uri, Range: f.cols.span(f.tf, id)})
		}
	}
	return out, true
}
