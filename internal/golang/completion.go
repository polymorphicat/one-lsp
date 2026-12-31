package golang

import (
	"crypto/sha256"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func completionKind(obj types.Object) int {
	switch v := obj.(type) {
	case *types.Func:
		if v.Type().(*types.Signature).Recv() != nil {
			return 2
		}
		return 3
	case *types.Builtin:
		return 3
	case *types.Const:
		return 21
	case *types.TypeName:
		if _, ok := v.Type().Underlying().(*types.Interface); ok {
			return 8
		}
		return 22
	case *types.PkgName:
		return 9
	case *types.Var:
		if v.IsField() {
			return 5
		}
	}
	return 6
}

func (idx *Index) Complete(uri, text string, p protocol.Position) []protocol.Completion {
	return idx.CompleteWithImports(uri, text, p, nil)
}

func (idx *Index) CompleteWithImports(uri, text string, p protocol.Position, loader *ImportLoader) []protocol.Completion {
	items := []protocol.Completion{}
	path := protocol.FilePath(uri)
	s := idx.files[path]
	if s == nil {
		return items
	}
	if text == "" {
		text = string(s.read())
	}
	prefix, end, ok := protocol.CompletionPrefix(text, p)
	if !ok {
		return items
	}
	start := end - len(prefix)
	const marker = "OneLspCursor"
	// Insert a temporary identifier so even "v." has a selector expression.
	// This check does not replace any cached declaration or editor text.
	dir := filepath.Dir(path)
	c := &checked{dir: dir, files: map[string]*unit{}, deps: map[string]bool{}}
	files := idx.parsePackage(c, s.variant, path, []byte(text[:end]+marker+text[end:]))
	defer func() {
		for _, u := range c.files {
			idx.fset.RemoveFile(u.file)
		}
	}()
	u := c.files[path]
	if u == nil {
		return items
	}
	pos := u.file.Pos(start)
	info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Scopes: map[ast.Node]*types.Scope{}}
	from := idx.pkgPath(dir)
	cfg := idx.config(idx.module(dir), from, c)
	pkg, _ := cfg.Check(from, idx.fset, files, &info)
	if pkg == nil {
		return items
	}
	site := completionContext(files, u.file, idx.fset, pos, &info)
	// Inside comments and literals the marker never becomes an identifier.
	if !site.identifier {
		return items
	}
	var replace protocol.Range
	if site.selector != nil {
		// Replace the entire selector identifier, even with a cursor in its
		// middle. The temporary ASCII marker occupies one UTF-16 unit per byte.
		replace = u.cols.span(u.file, site.selector.Sel)
		replace.End.Character -= uint32(len(marker))
	}
	seen := map[string]bool{}
	offer := func(path string, obj types.Object) {
		if !completionVisible(pkg, obj) || obj.Pos() == pos || !strings.HasPrefix(obj.Name(), prefix) {
			return
		}
		name := path + obj.Name()
		if seen[name] {
			return
		}
		seen[name] = true
		item := protocol.Completion{Label: name, Kind: completionKind(obj), Detail: types.ObjectString(obj, qual)}
		if site.selector != nil && (path != "" || replace.End != p) {
			item.TextEdit = &protocol.TextEdit{Range: replace, NewText: name}
		}
		rank := ""
		if site.expected != nil && site.expected != types.Typ[types.Invalid] {
			rank = "1"
			switch obj.(type) {
			case *types.Var, *types.Const, *types.Func:
				if obj.Type() != types.Typ[types.Invalid] && types.AssignableTo(obj.Type(), site.expected) {
					rank = "0"
				}
			}
		}
		if path != "" {
			item.FilterText = obj.Name()
			rank = "2" + rank
		}
		if rank != "" {
			item.SortText = rank + name
		}
		items = append(items, item)
	}
	add := func(obj types.Object) { offer("", obj) }
	if site.selector != nil {
		receiver := site.selector.X
		if id, ok := receiver.(*ast.Ident); ok {
			if edit, ok := idx.packageCompletions(id, site.file, &info, path, text, add, loader); ok {
				for i := range items {
					items[i].AdditionalTextEdits = []protocol.TextEdit{edit}
				}
			}
		}
		var chains chainSearch
		if info.Types[receiver].IsValue() && utf8.RuneCountInString(prefix) >= 2 {
			chains = chainSearch{pkg: pkg, prefix: prefix, call: site.call, info: &info, offer: offer, budget: maxChainMembers}
		}
		completeMembers(&info, receiver, pkg, func(obj types.Object, addressable bool) {
			add(obj)
			chains.follow(obj, addressable)
		})
		if chains.count > 0 {
			// Clients fall back to label when sortText is absent. Give
			// direct matches an explicit rank ahead of any chained match.
			for i := range items {
				if items[i].SortText == "" {
					items[i].SortText = "1" + items[i].Label
				}
			}
		}
	} else if (start == 0 || text[start-1] != '.') && !completeLiteral(&info, site.literal, pos, add) {
		completeScope(pkg.Scope(), pos, add)
	}
	slices.SortFunc(items, func(a, b protocol.Completion) int {
		if a.SortText != b.SortText {
			return strings.Compare(a.SortText, b.SortText)
		}
		return strings.Compare(a.Label, b.Label)
	})
	return items
}

type completionSite struct {
	identifier bool
	file       *ast.File
	selector   *ast.SelectorExpr
	call       *ast.CallExpr
	literal    *ast.CompositeLit
	expected   types.Type
}

func completionContext(files []*ast.File, target *token.File, fset *token.FileSet, pos token.Pos, info *types.Info) completionSite {
	var site completionSite
	for _, file := range files {
		if fset.File(file.Pos()) != target {
			continue
		}
		site.file = file
		var results *ast.FieldList
		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil || n.Pos() > pos || n.End() <= pos {
				return false
			}
			switch n := n.(type) {
			case *ast.Ident:
				site.identifier = n.Pos() == pos
			case *ast.SelectorExpr:
				if n.Sel.Pos() == pos {
					site.selector = n
				}
			case *ast.CallExpr:
				if sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok && sel.Sel.Pos() == pos {
					site.call = n
				}
			case *ast.CompositeLit:
				site.literal = n
			case *ast.FuncDecl:
				results = n.Type.Results
			case *ast.FuncLit:
				results = n.Type.Results
			case *ast.ReturnStmt:
				site.expected = resultType(info, results, completionSlot(n.Results, pos))
			case *ast.AssignStmt:
				if i := completionSlot(n.Rhs, pos); i >= 0 && i < len(n.Lhs) {
					site.expected = info.TypeOf(n.Lhs[i])
				}
			}
			return true
		})
		break
	}
	return site
}

// Only a direct value inherits its slot's type. For example, the expected
// type of "return a.b.c" applies to c, never to a or b.
func completionSlot(exprs []ast.Expr, pos token.Pos) int {
	for i, expr := range exprs {
		switch x := ast.Unparen(expr).(type) {
		case *ast.SelectorExpr:
			if x.Sel.Pos() == pos {
				return i
			}
		case *ast.Ident:
			if x.Pos() == pos {
				return i
			}
		}
	}
	return -1
}

func resultType(info *types.Info, results *ast.FieldList, slot int) types.Type {
	if results == nil || slot < 0 {
		return nil
	}
	for _, result := range results.List {
		slot -= max(1, len(result.Names))
		if slot < 0 {
			return info.TypeOf(result.Type)
		}
	}
	return nil
}

// A keyed struct literal accepts only unused direct fields. A lone identifier
// without a colon could also be a positional value, so keep scope suggestions.
func completeLiteral(info *types.Info, literal *ast.CompositeLit, pos token.Pos, add func(types.Object)) bool {
	if literal == nil {
		return false
	}
	typ := info.TypeOf(literal)
	if typ == nil {
		return false
	}
	if ptr, ok := typ.Underlying().(*types.Pointer); ok { // []*T{{...}}
		typ = ptr.Elem()
	}
	st, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	used := map[string]bool{}
	var atKey, keyed bool
	for _, elem := range literal.Elts {
		kv, explicit := elem.(*ast.KeyValueExpr)
		if explicit {
			elem, keyed = kv.Key, true
		}
		id, ok := elem.(*ast.Ident)
		if !ok {
			return false
		}
		if id.Pos() == pos {
			atKey = true
		} else if explicit {
			used[id.Name] = true
		} else {
			return false // Other positional elements rule out field names.
		}
	}
	if !atKey {
		return false
	}
	for i := 0; i < st.NumFields(); i++ {
		if field := st.Field(i); !used[field.Name()] {
			add(field)
		}
	}
	return keyed
}

// Only an unresolved receiver can cause a package import edit.
func (idx *Index) packageCompletions(id *ast.Ident, file *ast.File, info *types.Info, path, text string, add func(types.Object), loader *ImportLoader) (protocol.TextEdit, bool) {
	var edit protocol.TextEdit
	var pkg *types.Package
	var needsImport bool
	if pn, ok := info.Uses[id].(*types.PkgName); ok {
		pkg = pn.Imported()
	} else if info.Uses[id] == nil && info.TypeOf(id) == nil {
		if sha256.Sum256([]byte(text)) != idx.files[path].digest {
			return edit, false
		}
		pkg = idx.autoImports(path, file, map[string][]string{id.Name: nil}, loader)[id.Name]
		if pkg == nil {
			return edit, false
		}
		edit, needsImport = importEdit(text, []string{pkg.Path()}, nil)
		if !needsImport {
			return edit, false
		}
	}
	if pkg != nil {
		scope := pkg.Scope()
		for _, name := range scope.Names() {
			if token.IsExported(name) {
				add(scope.Lookup(name))
			}
		}
	}
	return edit, needsImport
}

func completeMembers(info *types.Info, receiver ast.Expr, pkg *types.Package, add func(types.Object, bool)) {
	typ := info.TypeOf(receiver)
	if typ == nil {
		return
	}
	tv := info.Types[receiver]
	methods := typ
	switch typ.Underlying().(type) {
	case *types.Pointer, *types.Interface:
	default:
		if tv.Addressable() {
			methods = types.NewPointer(typ)
		}
	}
	set := types.NewMethodSet(methods)
	for i := 0; i < set.Len(); i++ {
		add(set.At(i).Obj(), false)
	}
	if tv.IsType() {
		return
	}

	// Walk embedded fields but let go/types reject ambiguous promotions.
	visited := map[types.Type]bool{}
	var fields func(types.Type)
	fields = func(t types.Type) {
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			t = ptr.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok || visited[t] {
			return
		}
		visited[t] = true
		for i := 0; i < st.NumFields(); i++ {
			field := st.Field(i)
			if match, _, indirect := types.LookupFieldOrMethod(typ, tv.Addressable(), pkg, field.Name()); match == field {
				add(field, tv.Addressable() || indirect)
			}
			if field.Embedded() {
				fields(field.Type())
			}
		}
	}
	fields(typ)
}

func completeScope(scope *types.Scope, pos token.Pos, add func(types.Object)) {
	inner := scope.Innermost(pos)
	if inner == nil {
		inner = scope
	}
	for s := inner; s != nil; s = s.Parent() {
		for _, name := range s.Names() {
			_, obj := inner.LookupParent(name, pos)
			add(obj)
		}
	}
}
