package golang

import (
	"crypto/sha256"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Discover names only. Type-check just a single unambiguous SDK candidate;
// resolving a new selector must never fetch a module or execute go list.
func (idx *Index) stdDir(name string) (string, bool) {
	if idx.isolated || idx.build.GOROOT == "" {
		return "", false
	}
	root := filepath.Join(idx.build.GOROOT, "src")
	if idx.std == nil {
		idx.std = map[string]string{}
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			base := d.Name()
			if d.IsDir() {
				if base == "cmd" || base == "vendor" || base == "internal" || base == "testdata" || strings.HasPrefix(base, ".") {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") {
				return nil
			}
			dir := filepath.Dir(path)
			rel, _ := filepath.Rel(root, dir)
			if rel == "." {
				return nil
			}
			key := filepath.Base(dir)
			if prev, ok := idx.std[key]; ok && prev != dir {
				idx.std[key] = ""
			} else {
				idx.std[key] = dir
			}
			return nil
		})
	}
	dir, exists := idx.std[name]
	return dir, exists
}

// Limit edits to the import section. Preserve all comment attachments,
// explicit names (including blank/dot imports) and the cgo preamble.
func importEdit(src string, add []string, unused map[string]bool) (protocol.TextEdit, bool) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, parser.ImportsOnly|parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || f.Name == nil {
		return protocol.TextEdit{}, false
	}
	tf := fs.File(f.Pos())
	col := columns([]byte(src))
	nl := "\n"
	if strings.Contains(src, "\r\n") {
		nl = "\r\n"
	}
	var lines []string
	for _, imp := range add {
		lines = append(lines, "import "+strconv.Quote(imp))
	}
	after := tf.Offset(f.Name.End())
	start, end := after, after
	if len(f.Imports) > 0 {
		start = tf.Offset(f.Decls[0].Pos())
		end = tf.Offset(f.Decls[len(f.Decls)-1].End())
	}
	// Keep end-of-line comments with their import or package.
	for _, comment := range f.Comments {
		off := tf.Offset(comment.Pos())
		if off >= end && strings.Trim(src[end:off], " \t") == "" {
			end = tf.Offset(comment.End())
		}
	}
	if len(f.Imports) == 0 {
		start = end
		if len(lines) == 0 {
			return protocol.TextEdit{}, false
		}
		pos := col.position(tf, tf.Pos(end))
		return protocol.TextEdit{Range: protocol.Range{Start: pos, End: pos}, NewText: nl + nl + strings.Join(lines, nl)}, true
	}
	section := src[start:end]
	for _, d := range slices.Backward(f.Decls) {
		decl := d.(*ast.GenDecl)
		for _, spec := range slices.Backward(decl.Specs) {
			imp := spec.(*ast.ImportSpec)
			path, _ := strconv.Unquote(imp.Path.Value)
			if !unused[path] || path == "C" || imp.Name != nil || imp.Doc != nil || imp.Comment != nil || decl.Doc != nil {
				continue
			}
			left, right := tf.Offset(imp.Pos())-start, tf.Offset(imp.End())-start
			if !decl.Lparen.IsValid() {
				left = tf.Offset(decl.Pos()) - start
			}
			section = section[:left] + section[right:]
		}
	}
	section = strings.TrimSpace(section)
	if section != "" {
		lines = append([]string{section}, lines...)
	}
	raw := strings.Join(lines, "\n")
	if raw != "" {
		formatted, err := format.Source([]byte(raw))
		if err != nil {
			return protocol.TextEdit{}, false
		}
		raw = strings.ReplaceAll(strings.TrimSpace(string(formatted)), "\n", nl)
	}
	if raw == src[start:end] {
		return protocol.TextEdit{}, false
	}
	return protocol.TextEdit{Range: protocol.Range{Start: col.position(tf, tf.Pos(start)), End: col.position(tf, tf.Pos(end))}, NewText: raw}, true
}

func (idx *Index) Organize(uri string) []protocol.TextEdit {
	return idx.OrganizeWithImports(uri, nil)
}

func (idx *Index) OrganizeWithImports(uri string, loader *ImportLoader) []protocol.TextEdit {
	path := protocol.FilePath(uri)
	s := idx.files[path]
	if s == nil || idx.isolated {
		return nil
	}
	src := s.read()
	if sha256.Sum256(src) != s.digest {
		return nil
	}
	text := string(src)
	files := token.NewFileSet()
	f, err := parser.ParseFile(files, path, text, parseMode)
	if err != nil {
		return nil
	}
	u := idx.checkedFile(path)
	if u == nil {
		return nil
	}
	tf := files.File(f.Pos())
	names, unused := map[string][]string{}, map[string]bool{}
	for _, d := range u.problems {
		if d.Code == "go.type" && strings.HasSuffix(d.Message, " imported and not used") {
			name, err := strconv.Unquote(strings.TrimSuffix(d.Message, " imported and not used"))
			if err == nil {
				unused[name] = true
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if len(names) > maxAutoImports {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || !token.IsExported(sel.Sel.Name) || u.at(u.cols.position(tf, id.Pos())) != nil {
			return true
		}
		names[id.Name] = append(names[id.Name], sel.Sel.Name)
		return true
	})
	var add []string
	for _, pkg := range idx.autoImports(path, f, names, loader) {
		add = append(add, pkg.Path())
	}
	slices.Sort(add)
	if edit, ok := importEdit(text, add, unused); ok {
		return []protocol.TextEdit{edit}
	}
	return nil
}
