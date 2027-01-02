package lexical

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

var cppIdentityRHS = regexp.MustCompile(`^=\s*([a-zA-Z_]\w*)(?:\s+(?:_Nonnull|_Nullable|_Null_unspecified))?\s*;$`)
var cppAliasNote = regexp.MustCompile(`^\[\[clang::annotate\("[A-Za-z0-9_ ]+"\)\]\]$`)

// Conditional nullability annotations can split a using declaration
// across directives. For member lookup only, a pointer marked nullable
// or nonnull still points to the same record. Require identical underlying
// types in both arms of real directives. Never choose between two aliases.
func cppNullableAliases(p *ts.Parser, root *ts.Node, src []byte) []byte {
	if !bytes.Contains(src, []byte("using ")) || !bytes.Contains(src, []byte("_Null")) && !bytes.Contains(src, []byte("_Nonnull")) {
		return nil
	}
	shape := directiveSource(src, root)
	if shape == nil {
		return nil
	}
	tree := syntax.Parse(p, shape)
	if tree == nil {
		return nil
	}
	defer tree.Close()
	pp := nativeConditions{src: src}
	for start, budget := 0, 128; start < len(shape) && budget > 0; budget-- {
		i := bytes.IndexByte(shape[start:], '#')
		if i < 0 {
			break
		}
		pos := uint(start + i)
		start = int(pos + 1)
		group := tree.RootNode().NamedDescendantForByteRange(pos, pos+1)
		if group == nil || group.Kind() != "preproc_if" || group.ChildCount() < 2 {
			continue
		}
		last := group.Child(group.ChildCount() - 1)
		if last.Kind() != "#endif" || last.IsMissing() || last.StartByte() <= pos || last.StartByte()-pos > 1024 {
			continue
		}
		// A feature test containing a qualified name may not be a
		// recognized preprocessor expression. Its value is immaterial.
		first, body, ok := bytes.Cut(src[pos:last.StartByte()], []byte{'\n'})
		if !ok || bytes.HasSuffix(bytes.TrimSpace(first), []byte{'\\'}) {
			continue
		}
		next := group.ChildByFieldName("alternative")
		if next == nil {
			if cppAliasNote.Match(bytes.TrimSpace(body)) {
				pp.mask(group.StartByte(), group.EndByte())
			}
			continue
		}
		if next.Kind() != "preproc_else" || next.ChildCount() == 0 {
			continue
		}
		begin := pos + uint(len(first)) + 1
		if begin >= next.StartByte() || next.Child(0).EndByte() > last.StartByte() {
			continue
		}
		left := cppIdentityRHS.FindSubmatch(bytes.TrimSpace(src[begin:next.StartByte()]))
		right := cppIdentityRHS.FindSubmatch(bytes.TrimSpace(src[next.Child(0).EndByte():last.StartByte()]))
		if left == nil || right == nil || !bytes.Equal(left[1], right[1]) {
			continue
		}
		pp.mask(group.StartByte(), next.Child(0).EndByte())
		pp.mask(last.StartByte(), group.EndByte())
	}
	return pp.active
}

// Find the nearest actual type declaration where a template argument
// was written. Require a definite include path there, regardless of other
// headers visible to the final caller.
func (q *cppMemberLookup) typeDeclaration(u *cppUnit, n *ts.Node, name string) cppRecord {
	return q.typeDeclarationFor(u, n, name, cppAnyRecord)
}

func (q *cppMemberLookup) typeDeclarationFor(u *cppUnit, n *ts.Node, name string, shape cppRecordShape) cppRecord {
	if name == "" || len(name) > 512 || !q.collectRecords(name) {
		return cppRecord{}
	}
	use := nativeUse{name: name, scope: u.enclosingNamespace(n)}
	if strings.HasPrefix(name, "::") {
		use.name = name[2:]
		use.scope = ""
	}
	for key := range use.names() {
		r := q.recordFor(key, shape)
		if r.node != nil {
			top := r.node.Parent()
			if top != nil && top.Kind() == "template_declaration" {
				top = top.Parent()
			}
			if top == nil {
				return cppRecord{}
			}
			switch top.Kind() {
			case "translation_unit", "declaration_list", "preproc_if", "preproc_ifdef":
			default:
				return cppRecord{}
			}
			if r.u.file == u.file {
				if r.node.StartByte() >= n.StartByte() {
					return cppRecord{}
				}
			} else if !slices.Contains(q.walkHeaders(u.file, u.visibleImports(u.span(n).Start), true), r.u.file) {
				return cppRecord{}
			}
			return r
		}
		for _, h := range q.headers {
			if _, exists := h.exports[key]; exists {
				return cppRecord{}
			}
		}
	}
	return cppRecord{}
}

func cppOneType(u *cppUnit, n *ts.Node) (string, *ts.Node) {
	if n == nil || n.HasError() {
		return "", nil
	}
	leaf := n
	for leaf != nil && leaf.Kind() == "qualified_identifier" {
		leaf = leaf.ChildByFieldName("name")
	}
	if leaf == nil || leaf.Kind() != "template_type" {
		return "", nil
	}
	args := leaf.ChildByFieldName("arguments")
	if args == nil || args.NamedChildCount() != 1 || args.NamedChild(0).Kind() != "type_descriptor" {
		return "", nil
	}
	return strings.TrimSpace(string(u.src[n.StartByte():args.StartByte()])), args.NamedChild(0)
}

// Follow only templates of the form Alias<T> = T or Alias<T> = Next<T>.
// A transform that adds a qualifier, pointer or second argument is not
// transparent. A cycle is bounded by the same small depth limit.
func (q *cppMemberLookup) identityTemplate(u *cppUnit, n *ts.Node, name string) bool {
	for range 4 {
		alias := q.typeDeclaration(u, n, name)
		if alias.node == nil || alias.node.Kind() != "alias_declaration" || alias.node.HasError() || alias.node.Parent() == nil || alias.node.Parent().Kind() != "template_declaration" {
			return false
		}
		param := alias.u.templateParameter(alias.node.Parent())
		desc := alias.node.ChildByFieldName("type")
		if param == "" || desc == nil || desc.NamedChildCount() != 1 {
			return false
		}
		u, n = alias.u, desc.ChildByFieldName("type")
		if u.text(n) == param {
			return true
		}
		var arg *ts.Node
		name, arg = cppOneType(u, n)
		if arg == nil || u.text(arg) != param {
			return false
		}
	}
	return false
}

// A smart pointer with the default deleter has a known operator->.
// Accept only one pointee type. A custom deleter can change pointer.
func (q *cppMemberLookup) smartPointer(c cppRecord, n *ts.Node) string {
	name, arg := cppOneType(c.u, n)
	if arg == nil {
		return ""
	}
	if name != "std::unique_ptr" && name != "std::shared_ptr" && q.identityTemplate(c.u, n, name) {
		if arg.NamedChildCount() != 1 {
			return ""
		}
		name, arg = cppOneType(c.u, arg.ChildByFieldName("type"))
	}
	if arg == nil || arg.NamedChildCount() != 1 || (name != "std::unique_ptr" && name != "std::shared_ptr") {
		return ""
	}
	// A workspace class of the same name may implement operator->
	// differently. Use the standard contract only for a system include.
	memory := false
	for i, spec := range c.u.imports[:c.u.visibleImports(c.u.span(n).Start)] {
		if spec == "<memory>" {
			if _, maybe := slices.BinarySearch(c.u.optional, i); !maybe && q.imported(c.u.file, spec) == nil {
				memory = true
			}
		}
	}
	if !memory || q.typeDeclaration(c.u, n, name).node != nil {
		return ""
	}
	typ := arg.ChildByFieldName("type")
	if typ == nil || typ.Kind() != "type_identifier" {
		return ""
	}
	// A nested type may be declared in class and defined later in
	// the implementation file. Require the declaration in this class.
	body := c.node.ChildByFieldName("body")
	for i := uint(0); i < body.NamedChildCount(); i++ {
		decl := body.NamedChild(i)
		if decl.Kind() != "field_declaration" || decl.HasError() || decl.StartByte() >= n.StartByte() {
			continue
		}
		rec := decl.ChildByFieldName("type")
		if rec == nil || rec.Kind() != "struct_specifier" && rec.Kind() != "class_specifier" {
			continue
		}
		if c.u.text(rec.ChildByFieldName("name")) == c.u.text(typ) {
			return c.ns + c.u.text(c.node.ChildByFieldName("name")) + "::" + c.u.text(typ) + "*"
		}
	}
	return ""
}
