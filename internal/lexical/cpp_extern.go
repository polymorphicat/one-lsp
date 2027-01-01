package lexical

import (
	"bytes"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Pair a namespace-scope variable definition with a single visible
// extern of identical type. A prototype can look like direct initialization
// with one identifier. Require evidence that the identifier names a value.
func (q *cppCompletion) externDeclaration(u *cppUnit, id *ts.Node, visible int) protocol.Location {
	if id == nil || id.Kind() != "identifier" || id.Parent() == nil {
		return protocol.Location{}
	}
	decl := id.Parent()
	var arg string
	switch decl.Kind() {
	case "init_declarator":
		decl = decl.Parent()
	case "function_declarator":
		params := decl.ChildByFieldName("parameters")
		if params == nil || params.NamedChildCount() != 1 {
			return protocol.Location{}
		}
		p := params.NamedChild(0)
		if p.Kind() != "parameter_declaration" || p.NamedChildCount() != 1 || p.NamedChild(0).Kind() != "type_identifier" {
			return protocol.Location{}
		}
		arg = u.text(p.NamedChild(0))
		if bytes.Contains(u.src[:id.StartByte()], []byte(arg)) {
			return protocol.Location{}
		}
		decl = decl.Parent()
	}
	if !u.namespaceVariable(decl, false) {
		return protocol.Location{}
	}
	if name, _ := declarator(decl.ChildByFieldName("declarator")); name == nil || name.Id() != id.Id() {
		return protocol.Location{}
	}
	ns := u.enclosingNamespace(id)
	name := u.text(id)
	key := ns + name
	if existing, ok := u.exports[key]; ok && existing.module != "" {
		return protocol.Location{}
	}
	use := nativeUse{name: key, visible: visible}
	hit := q.nativeDefinitions(u.file, use)
	if len(hit) != 1 {
		return protocol.Location{}
	}
	h := q.files[protocol.FilePath(hit[0].URI)]
	dst := &cppUnit{file: h, src: q.hints.source(h)}
	if len(dst.src) == 0 {
		return protocol.Location{}
	}
	target := q.identifierAt(dst, hit[0].Range.Start)
	if dst.tree != nil {
		defer dst.tree.Close()
	}
	if target == nil || target.Kind() != "identifier" || dst.text(target) != name || dst.enclosingNamespace(target) != ns {
		return protocol.Location{}
	}
	header := target.Parent()
	if !dst.namespaceVariable(header, true) || dst.text(header.ChildByFieldName("type")) != u.text(decl.ChildByFieldName("type")) {
		return protocol.Location{}
	}
	for _, qual := range []string{"const", "volatile", "constexpr"} {
		if u.qualifier(decl, qual) != dst.qualifier(header, qual) {
			return protocol.Location{}
		}
	}
	if arg != "" && !dst.hasEnumerator(header, arg) {
		return protocol.Location{}
	}
	return hit[0]
}

func (u *cppUnit) namespaceVariable(decl *ts.Node, external bool) bool {
	if decl == nil || decl.Kind() != "declaration" || decl.HasError() || unknownNativeCondition(decl, u.src, nil) || decl.ChildByFieldName("type") == nil || u.storageClass(decl, "extern") != external || u.storageClass(decl, "static") || cppChildKind(decl, ",") {
		return false
	}
	for p := decl.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "namespace_definition":
			if p.ChildByFieldName("name") == nil {
				return false
			}
		case "translation_unit", "declaration_list", "preproc_if", "preproc_ifdef":
		default:
			return false
		}
	}
	return true
}

func (u *cppUnit) hasEnumerator(decl *ts.Node, name string) bool {
	for n := decl.PrevNamedSibling(); n != nil; n = n.PrevNamedSibling() {
		if n.Kind() != "enum_specifier" || n.HasError() || cppChildKind(n, "class") || cppChildKind(n, "struct") {
			continue
		}
		body := n.ChildByFieldName("body")
		if body == nil {
			continue
		}
		for i := uint(0); i < body.NamedChildCount(); i++ {
			e := body.NamedChild(i)
			if e.Kind() == "enumerator" && u.text(e.ChildByFieldName("name")) == name {
				return true
			}
		}
	}
	return false
}
