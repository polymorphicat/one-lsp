package jvm

import "strings"

// Scala uses the same file-local records and late JVM bindings as Java and
// Kotlin. Nothing from the native tree survives this pass.
func (b *builder) scalaFile(root *node) {
	// Sequential package clauses are relative to the preceding one.
	for i := uint(0); i < root.NamedChildCount(); i++ {
		n := root.NamedChild(i)
		if b.kind(n) == "package_clause" && b.field(n, "body") == nil {
			if b.pkg != "" && len(b.scalaPackages) < maxDepth {
				b.scalaPackages = append(b.scalaPackages, b.pkg)
			}
			b.pkg = join(b.pkg, b.text(b.field(n, "name")))
		}
	}
	b.walkScala(root, nil, "", b.pkg, nil)
}

func (b *builder) scalaImport(n *node, owner string, scope *node) {
	save := func(site importSite, local string) {
		if scope != nil {
			site.scoped = &scalaImportScope{owner: owner, local: local, span: b.span(scope)}
		}
		b.importSites = append(b.importSites, site)
	}
	// Keep the original name for references, even when a selector renames it.
	add := func(prefix string, sel *node, span Range) {
		id := sel
		local := ""
		switch b.kind(sel) {
		case "namespace_wildcard":
			if prefix != "" {
				if scope == nil {
					b.stars = append(b.stars, prefix)
				}
				save(importSite{path: prefix, span: span, name: b.span(sel), star: true}, "")
			}
			return
		case "arrow_renamed_identifier", "as_renamed_identifier":
			id = b.field(sel, "name")
			local = strings.Trim(b.text(b.field(sel, "alias")), "`")
		case "identifier":
		default:
			return
		}
		if id == nil || id.IsMissing() || local == "_" {
			return
		}
		name := strings.Trim(b.text(id), "`")
		if local == "" {
			local = name
		}
		path := join(prefix, name)
		if scope == nil {
			b.imports[local] = path
		}
		save(importSite{path: path, span: span, name: b.span(id)}, local)
	}
	var prefix string
	var last *node
	flush := func() {
		if last != nil {
			add(prefix, last, b.span(last))
		}
		prefix, last = "", nil
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if b.kind(c) == "," {
			flush()
			continue
		}
		if !c.IsNamed() || c.IsExtra() {
			continue
		}
		if last != nil {
			prefix = join(prefix, strings.Trim(b.text(last), "`"))
			// The qualifier in "import model.Row.apply" selects the object
			// Row. The final selector alone binds the imported name.
			span := b.span(last)
			save(importSite{path: prefix, span: span, name: span, qualifier: true}, "")
		}
		if b.kind(c) == "namespace_selectors" {
			for k := uint(0); k < c.NamedChildCount(); k++ {
				s := c.NamedChild(k)
				add(prefix, s, b.span(s))
			}
			last = nil
		} else {
			last = c
		}
	}
	flush()
}

// By-name parameters change how an argument is evaluated, not the
// members or overloads visible on its value.
func (b *builder) scalaDeclaredType(n *node) *node {
	if n != nil && b.kind(n) == "lazy_parameter_type" {
		return b.field(n, "type")
	}
	return n
}

func (b *builder) scalaType(n *node) string {
	n = b.scalaDeclaredType(n)
	t, _, _ := strings.Cut(b.text(n), "[")
	return strings.TrimSpace(t)
}

func (b *builder) walkScala(n, parent *node, parentKind, owner string, scope *node) {
	var infer *symbol
	var tuple []*symbol
	var value *node
	nodeKind := b.kind(n)
	switch nodeKind {
	case "package_clause":
		if body := b.field(n, "body"); body != nil {
			pkg := join(owner, b.text(b.field(n, "name")))
			if owner == b.pkg && n.Parent().NamedChildCount() == 1 {
				b.pkg = pkg
			}
			b.walkScala(body, n, nodeKind, pkg, nil)
		}
		return
	case "import_declaration":
		if scope == nil && owner != b.pkg {
			scope = parent
		}
		b.scalaImport(n, owner, scope)
		return
	case "class_definition", "object_definition", "trait_definition", "enum_definition", "package_object", "type_definition":
		kind := class
		if b.kind(n) == "trait_definition" {
			kind = iface
		}
		if s := b.declare(n, b.field(n, "name"), owner, kind, scope); s != nil {
			s.static = b.kind(n) == "object_definition"
			b.scalaParameters(s, n)
			switch nodeKind {
			case "class_definition":
				b.scalaConstructor(s, n)
			case "type_definition":
				// A named upper bound also guarantees that type's members.
				target := b.field(n, "type")
				if bound := child(n, "upper_bound"); target == nil && bound != nil {
					target = b.field(bound, "type")
				}
				if target != nil && child(n, "opaque_modifier") == nil {
					switch b.kind(target) {
					case "type_identifier", "stable_type_identifier", "generic_type":
						b.setScalaType(s, target)
					}
				}
			}
			owner, scope = s.path(), nil
			if ext := b.field(n, "extend"); ext != nil {
				for i := uint(0); i < ext.ChildCount(); i++ {
					if ext.FieldNameForChild(uint32(i)) == "type" {
						s.bases = append(s.bases, b.scalaType(ext.Child(i)))
						b.baseArguments(s, child(ext.Child(i), "type_arguments"))
					}
				}
			}
		}
	case "function_definition", "function_declaration":
		kind := method
		if owner == b.pkg {
			kind = function
		}
		if s := b.declare(n, b.field(n, "name"), owner, kind, scope); s != nil {
			b.scalaParameters(s, n)
			b.setScalaType(s, b.field(n, "return_type"))
			if parentKind == "extension_definition" {
				if p := child(b.field(parent, "parameters"), "parameter"); p != nil {
					s.extension = b.scalaType(b.field(p, "type"))
				}
			}
			// Match the first parameter list. Later lists can be implicit.
			if params := child(n, "parameters"); params != nil {
				for i := uint(0); i < params.NamedChildCount(); i++ {
					p := params.NamedChild(i)
					if b.kind(p) != "parameter" {
						continue
					}
					typ := b.field(p, "type")
					s.params = append(s.params, b.scalaType(typ))
					s.formals = append(s.formals, namedFormal{
						name:     strings.Trim(b.text(b.field(p, "name")), "`"),
						optional: b.field(p, "default_value") != nil,
					})
					if strings.HasSuffix(b.text(typ), "*") {
						s.maxArgs = -1
						break
					}
					s.maxArgs++
					if !s.formals[len(s.formals)-1].optional {
						s.minArgs++
					}
				}
			}
			if s.typ == "" {
				infer, value = s, b.field(n, "body")
				if s.name == "unapply" {
					tuple = []*symbol{s}
				}
			}
		}
		scope = n
	case "case_clause":
		b.scalaCase(n, owner)
		scope = n
	case "parameters":
		if parentKind == "extension_definition" {
			scope = parent
		}
	case "extends_clause":
		// The parent type is selected in the surrounding scope, before
		// the subclass exists. In particular, super here names its parent.
		owner, _ = split(owner)
	case "lambda_expression":
		b.scalaLambda(n, owner)
		scope = n
	case "block", "indented_block", "for_expression":
		scope = n
	case "class_parameter", "parameter", "val_definition", "var_definition", "val_declaration", "var_declaration", "simple_enum_case", "full_enum_case":
		id := b.field(n, "name")
		if id == nil {
			id = b.field(n, "pattern")
		}
		// An ordinary constructor parameter is visible in its class body
		// but only val/var parameters and case fields are public members.
		if nodeKind == "class_parameter" && !childToken(n, "val") && !childToken(n, "var") {
			if decl := parent.Parent(); decl != nil && !childToken(decl, "case") {
				scope = decl
			}
		}
		kind := field
		if scope != nil {
			kind = variable
		}
		if id != nil && b.kind(id) == "tuple_pattern" && nodeKind == "val_definition" && id.NamedChildCount() <= maxScalaTupleEntries {
			value = b.field(n, "value")
			tuple = make([]*symbol, id.NamedChildCount())
			for i := range tuple {
				part := id.NamedChild(uint(i))
				if b.kind(part) == "identifier" && scalaVariable(b.text(part)) {
					tuple[i] = b.declare(n, part, owner, kind, scope)
				}
			}
		}
		if id != nil && b.kind(id) == "identifier" {
			if s := b.declare(n, id, owner, kind, scope); s != nil {
				s.mutable = nodeKind == "var_definition" || nodeKind == "var_declaration" || nodeKind == "class_parameter" && childToken(n, "var")
				s.static = nodeKind == "simple_enum_case" || nodeKind == "full_enum_case"
				b.setScalaType(s, b.scalaDeclaredType(b.field(n, "type")))
				if s.typ == "" {
					infer, value = s, b.field(n, "value")
				}
			}
		}
	case "identifier", "type_identifier", "operator_identifier":
		// In s"$s" only the interpolated expression refers to a local s.
		if parentKind == "interpolated_string_expression" {
			return
		}
		// A right-associative operator's receiver is written after it.
		// Cached receiver chains must point backwards, so leave these
		// operators unresolved rather than binding them to the left side.
		if parentKind == "infix_expression" && nodeKind == "operator_identifier" && strings.HasSuffix(b.text(n), ":") {
			return
		}
		b.addReference(n, parent, parentKind, owner)
		if parentKind == "case_class_pattern" && nodeKind == "type_identifier" {
			// An extractor addresses the companion's unapply, even though
			// the grammar calls its identifier a type.
			if r := b.expression(n); r != nil {
				r.scalaTerm = true
			}
		}
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.walkScala(n.NamedChild(i), n, nodeKind, owner, scope)
	}
	switch nodeKind {
	case "infix_expression":
		// x execute y selects execute on x, never a local declaration.
		if op := b.expression(b.field(n, "operator")); op != nil {
			left, right := b.field(n, "left"), b.field(n, "right")
			op.qualified, op.receiver = true, b.expression(left)
			if right != nil {
				op.arguments = []argument{b.callArgument(right)}
				b.scalaPlaceholder(op, right)
			}
		}
	case "instance_expression":
		b.call(n)
	case "call_expression":
		if fn := b.field(n, "function"); fn != nil && b.kind(fn) != "call_expression" {
			b.call(n)
		}
	}
	if len(tuple) > 0 {
		b.scalaTupleResult(value, tuple)
	}
	if infer != nil {
		infer.init = b.expression(value)
	}
}
