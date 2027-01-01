package lexical

import (
	"bytes"
	"regexp"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func cppDeclaredType(u *cppUnit, decl, d *ts.Node) string {
	t := u.text(decl.ChildByFieldName("type"))
	for ; d != nil; d = d.ChildByFieldName("declarator") {
		switch d.Kind() {
		case "pointer_declarator", "abstract_pointer_declarator":
			t += "*"
		case "function_declarator":
			for i := uint(0); i < d.NamedChildCount(); i++ {
				child := d.NamedChild(i)
				if child.Kind() == "trailing_return_type" && child.NamedChildCount() == 1 {
					desc := child.NamedChild(0)
					return cppDeclaredType(u, desc, desc.ChildByFieldName("declarator"))
				}
			}
		}
	}
	return t
}

type cppRecord struct {
	u    *cppUnit
	node *ts.Node
	ns   string
}

func (u *cppUnit) enclosingNamespace(n *ts.Node) string {
	return u.enclosingScope(n, false)
}

func (u *cppUnit) enclosingScope(n *ts.Node, classes bool) string {
	var ns string
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "namespace_definition" || classes && (p.Kind() == "class_specifier" || p.Kind() == "struct_specifier") {
			ns = u.text(p.ChildByFieldName("name")) + "::" + ns
		}
	}
	return ns
}

// Use spelling only to shortlist files. A match must be a real declaration
// in the requested namespace, never a forward declaration or a comment.
func (q *cppCompletion) record(name string) cppRecord {
	return q.recordFor(name, cppAnyRecord)
}

var cppRecordPrefix = regexp.MustCompile(`\b(?:class|struct)(?:\s+[A-Za-z_]\w*){0,2}\s+$`)

type cppRecordShape uint8

const (
	cppAnyRecord cppRecordShape = iota
	cppOneTypeArgument
	cppFunctionPointerArgument
	cppFunctionArgument
	cppConstFunctionArgument
)

// A nonempty template-id cannot name an explicit zero-argument
// specialization. Other specializations still require type matching.
func (q *cppCompletion) recordFor(name string, shape cppRecordShape) cppRecord {
	var found cppRecord
	leaf := name
	if sep := strings.LastIndex(name, "::"); sep >= 0 {
		leaf = name[sep+2:]
	}
	if leaf == "" || len(name) > 512 {
		return found
	}
	key := []byte(leaf)
	remaining := 4096
	for _, u := range q.units {
		if q.ctx != nil && q.ctx.Err() != nil {
			return cppRecord{}
		}
		for from := 0; from < len(u.src); {
			i := bytes.Index(u.src[from:], key)
			if i < 0 {
				break
			}
			start := from + i
			from = start + len(key)
			if start > 0 && !strings.ContainsRune(" \t\r\n", rune(u.src[start-1])) && !bytes.HasSuffix(u.src[:start], []byte("::")) {
				continue
			}
			tail := bytes.TrimLeft(u.src[from:], " \t\r\n")
			if bytes.HasPrefix(tail, []byte("final")) {
				tail = bytes.TrimLeft(tail[len("final"):], " \t\r\n")
			}
			specialized := bytes.HasPrefix(tail, []byte("<"))
			if specialized && !cppRecordPrefix.Match(u.src[max(0, start-512):start]) {
				continue
			}
			if len(tail) == 0 || !strings.ContainsRune("{:=<#", rune(tail[0])) || bytes.HasPrefix(tail, []byte("::")) {
				continue
			}
			remaining--
			if remaining < 0 {
				return cppRecord{}
			}
			root := q.parse(u)
			if root == nil {
				return cppRecord{}
			}
			id := root.NamedDescendantForByteRange(uint(start), uint(from))
			if id == nil || id.Kind() != "type_identifier" || u.text(id) != leaf {
				continue
			}
			if specialized && id.Parent() != nil && id.Parent().Kind() == "template_type" {
				decl := id.Parent().Parent()
				if args := id.Parent().ChildByFieldName("arguments"); shape != cppAnyRecord && args != nil && args.NamedChildCount() == 0 && !args.HasError() {
					continue
				}
				if decl != nil && (decl.Kind() == "struct_specifier" || decl.Kind() == "class_specifier") &&
					(decl.ChildByFieldName("body") != nil || decl.Parent() != nil && decl.Parent().Kind() == "template_declaration") &&
					u.enclosingScope(decl, true)+leaf == name {
					if shape != cppFunctionPointerArgument && shape != cppFunctionArgument || unknownNativeCondition(decl, u.src, nil) {
						return cppRecord{}
					}
					pattern := u.callbackSpecialization(decl)
					if shape == cppFunctionArgument && pattern == cppConstFunctionArgument {
						continue
					}
					if found.node != nil || shape != pattern {
						return cppRecord{}
					}
					found = cppRecord{u, decl, u.enclosingScope(decl, true)}
				}
				continue
			}
			id = nativeQualifiedName(id)
			n := id.Parent()
			if n == nil {
				continue
			}
			switch n.Kind() {
			case "alias_declaration":
			case "class_specifier", "struct_specifier", "union_specifier":
				if n.ChildByFieldName("body") == nil {
					continue
				}
			default:
				continue
			}
			if id2 := n.ChildByFieldName("name"); id2 == nil || id2.Id() != id.Id() {
				continue
			}
			ns := q.namespaceAt(u.file, uint32(n.StartPosition().Row)) + u.enclosingScope(n, true)
			if ns+u.text(id) != name {
				continue
			}
			if shape == cppFunctionPointerArgument || shape == cppFunctionArgument || found.node != nil || unknownNativeCondition(n, u.src, nil) {
				return cppRecord{}
			}
			found = cppRecord{u, n, ns}
		}
	}
	return found
}

func (q *cppCompletion) members(typ string, visit func(string, string, string, int)) {
	q.budget--
	if typ == "" || len(typ) > 512 || q.budget < 0 {
		return
	}
	typ, constant := strings.CutPrefix(typ, "const ")
	inherit := func(name string) string {
		if constant {
			return "const " + name
		}
		return name
	}
	name, args, _ := strings.Cut(strings.TrimPrefix(typ, "::"), "<")
	c := q.record(name)
	u, n := c.u, c.node
	if n == nil {
		return
	}
	args = strings.TrimSuffix(args, ">")
	var param cppFunction
	// Only substitute a single template argument. A multi-argument
	// receiver still has known members, but no inferred parameter type.
	if parent := n.Parent(); !strings.Contains(args, ",") && args != "" && parent != nil && parent.Kind() == "template_declaration" {
		params := parent.ChildByFieldName("parameters")
		if params != nil && params.NamedChildCount() > 0 && params.NamedChild(0).Kind() == "type_parameter_declaration" {
			param.parameter = u.text(params.NamedChild(0).NamedChild(0))
		}
	}
	qualify := func(t string) string {
		if t == "" || len(t) > 512 {
			return ""
		}
		if t == param.parameter {
			return args
		}
		if strings.HasPrefix(t, "::") || c.ns != "" && strings.HasPrefix(t, c.ns) {
			return param.substitute(t, args)
		}
		return c.ns + param.substitute(t, args)
	}
	if n.Kind() == "alias_declaration" {
		if t := n.ChildByFieldName("type"); t != nil {
			target := qualify(u.text(t.ChildByFieldName("type")))
			// A bare argument in an alias is resolved at its declaration.
			if head, a, ok := strings.Cut(target, "<"); ok && c.ns != "" && cppIdentifier.FindString(a)+">" == a {
				target = head + "<" + c.ns + a
			}
			q.members(inherit(target), visit)
		}
		return
	}
	// A declaration hides every same-name base member, even if it is
	// private, deleted or not callable on this receiver.
	hidden := c.publicFields(constant, func(id, d, decl *ts.Node, kind int) {
		visit(u.text(id), typ, qualify(cppDeclaredType(u, decl, d)), kind)
	})
	c.publicBases(func(base string) {
		q.members(inherit(qualify(base)), func(name, owner, result string, kind int) {
			if hidden[name] == 0 {
				visit(name, owner, result, kind)
			}
		})
	})
}

func (c cppRecord) publicBases(visit func(string)) {
	u, n := c.u, c.node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		base := n.NamedChild(i)
		if base.Kind() != "base_class_clause" {
			continue
		}
		visible := n.Kind() == "struct_specifier"
		for j := uint(0); j < base.NamedChildCount(); j++ {
			part := base.NamedChild(j)
			switch part.Kind() {
			case "access_specifier":
				visible = u.text(part) == "public"
			case "type_identifier", "qualified_identifier", "template_type":
				if visible {
					visit(u.text(part))
				}
				visible = n.Kind() == "struct_specifier"
			}
		}
	}
}

func (c cppRecord) publicFields(constant bool, visit func(*ts.Node, *ts.Node, *ts.Node, int)) map[string]int {
	return c.fields(constant, cppPublic, visit)
}

// A conditional constructor or method cannot change the accessibility
// of subsequent declarations. Check all arms, including the else block.
func plainConditionalFields(group *ts.Node) bool {
	if group.HasError() {
		return false
	}
	for arm := group; arm != nil; arm = arm.ChildByFieldName("alternative") {
		condition := arm.ChildByFieldName("name")
		if condition == nil {
			condition = arm.ChildByFieldName("condition")
		}
		if arm.Kind() == "preproc_else" {
			condition = arm.Child(0)
		}
		if condition == nil {
			return false
		}
		for n := condition.NextNamedSibling(); n != nil; n = n.NextNamedSibling() {
			switch n.Kind() {
			case "field_declaration", "declaration", "function_definition", "comment", "preproc_elif", "preproc_else":
			default:
				return false
			}
		}
	}
	return true
}

type cppAccessLevel uint8

const (
	cppPublic cppAccessLevel = iota
	cppProtected
	cppPrivate
)

func (c cppRecord) fields(constant bool, access cppAccessLevel, visit func(*ts.Node, *ts.Node, *ts.Node, int)) map[string]int {
	return c.declarators(constant, access, false, visit)
}

func (c cppRecord) declarators(constant bool, access cppAccessLevel, callOperator bool, visit func(*ts.Node, *ts.Node, *ts.Node, int)) map[string]int {
	hidden := map[string]int{}
	u, n := c.u, c.node
	body := n.ChildByFieldName("body")
	level := cppPublic
	if n.Kind() == "class_specifier" {
		level = cppPrivate
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		decl := body.NamedChild(i)
		if decl.Kind() == "preproc_if" || decl.Kind() == "preproc_ifdef" {
			// An unresolved group can change access for subsequent
			// members. Plain field declarations alone leave it unchanged.
			if !plainConditionalFields(decl) {
				level = cppPrivate
			}
			continue
		}
		if decl.Kind() == "access_specifier" {
			switch u.text(decl) {
			case "public":
				level = cppPublic
			case "protected":
				level = cppProtected
			default:
				level = cppPrivate
			}
			continue
		}
		if decl.Kind() == "template_declaration" && decl.NamedChildCount() > 0 {
			decl = decl.NamedChild(decl.NamedChildCount() - 1)
		}
		if decl.Kind() != "field_declaration" && decl.Kind() != "function_definition" && decl.Kind() != "declaration" {
			continue
		}
		for j := uint(0); j < decl.ChildCount(); j++ {
			if decl.FieldNameForChild(uint32(j)) != "declarator" {
				continue
			}
			d := decl.Child(j)
			id, params := declarator(d)
			if id == nil || id.EndByte()-id.StartByte() > 256 || (id.Kind() == "operator_name") != callOperator || u.text(id) == u.text(n.ChildByFieldName("name")) {
				continue
			}
			name := u.text(id)
			if callOperator {
				name = strings.Join(strings.Fields(name), "")
				if name != "operator()" {
					continue
				}
			}
			hidden[name]++
			if level > access || cppChildKind(decl, "delete_method_clause") {
				continue
			}
			kind := 5
			if params != nil {
				if constant && !u.qualifier(params.Parent(), "const") && !cppChildKind(decl, "storage_class_specifier") {
					continue
				}
				kind = 2
			}
			visit(id, d, decl, kind)
		}
	}
	return hidden
}

// A bare receiver type in a namespace cannot be assumed to name a
// similarly spelled record in the global scope.
func (u *cppUnit) receiverType(decl, d *ts.Node) string {
	typ := cppDeclaredType(u, decl, d)
	if t := decl.ChildByFieldName("type"); t != nil && (t.Kind() == "type_identifier" || t.Kind() == "template_type") {
		scope := u.enclosingNamespace(decl)
		// A name with no local binding in an unnamed namespace is looked
		// up in its enclosing namespace. Never export the unnamed scope.
		if scope == "::" || strings.HasSuffix(scope, "::::") {
			if r, ok := u.refAt(u.pos(int(t.StartByte()))); ok && r.target.module == included {
				for scope == "::" || strings.HasSuffix(scope, "::::") {
					scope = strings.TrimSuffix(scope, "::")
				}
			}
		}
		typ = scope + typ
	}
	return typ
}
