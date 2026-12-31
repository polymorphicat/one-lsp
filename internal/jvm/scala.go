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

func (b *builder) scalaImport(n *node) {
	// Keep the original name for references, even when a selector renames it.
	add := func(prefix string, sel *node, span Range) {
		id := sel
		local := ""
		switch b.kind(sel) {
		case "namespace_wildcard":
			if prefix != "" {
				b.stars = append(b.stars, prefix)
				b.importSites = append(b.importSites, importSite{path: prefix, span: span, name: b.span(sel), star: true})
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
		b.imports[local] = path
		b.importSites = append(b.importSites, importSite{path: path, span: span, name: b.span(id)})
	}
	var prefix string
	var first, last *node
	flush := func() {
		if last != nil {
			add(prefix, last, Range{Start: b.span(first).Start, End: b.span(last).End})
		}
		prefix, first, last = "", nil, nil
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
		if first == nil {
			first = c
		}
		if last != nil {
			prefix = join(prefix, strings.Trim(b.text(last), "`"))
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

func (b *builder) scalaType(n *node) string {
	t, _, _ := strings.Cut(b.text(n), "[")
	return strings.TrimSpace(t)
}

func (b *builder) walkScala(n, parent *node, parentKind, owner string, scope *node) {
	var infer *symbol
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
		// Don't leak a method-local import into other methods.
		if scope == nil && owner == b.pkg {
			b.scalaImport(n)
		}
		return
	case "class_definition", "object_definition", "trait_definition", "enum_definition", "package_object", "type_definition":
		kind := class
		if b.kind(n) == "trait_definition" {
			kind = iface
		}
		if s := b.declare(n, b.field(n, "name"), owner, kind, scope); s != nil {
			s.static = b.kind(n) == "object_definition"
			switch nodeKind {
			case "class_definition":
				b.scalaConstructor(s, n)
			case "type_definition":
				// Only transparent aliases to named types can be followed.
				if target := b.field(n, "type"); target != nil && child(n, "opaque_modifier") == nil {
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
					if strings.HasSuffix(b.text(typ), "*") {
						s.maxArgs = -1
						break
					}
					s.maxArgs++
					if b.field(p, "default_value") == nil {
						s.minArgs++
					}
				}
			}
			if s.typ == "" {
				infer, value = s, b.field(n, "body")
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
	case "block", "indented_block", "lambda_expression", "for_expression":
		scope = n
	case "class_parameter", "parameter", "val_definition", "var_definition", "val_declaration", "var_declaration", "simple_enum_case", "full_enum_case":
		id := b.field(n, "name")
		if id == nil {
			id = b.field(n, "pattern")
		}
		kind := field
		if scope != nil {
			kind = variable
		}
		if id != nil && b.kind(id) == "identifier" {
			if s := b.declare(n, id, owner, kind, scope); s != nil {
				b.setScalaType(s, b.field(n, "type"))
				if s.typ == "" {
					infer, value = s, b.field(n, "value")
				}
			}
		}
	case "identifier", "type_identifier":
		b.addReference(n, parent, parentKind, owner)
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.walkScala(n.NamedChild(i), n, nodeKind, owner, scope)
	}
	switch nodeKind {
	case "instance_expression":
		b.call(n)
	case "call_expression":
		if fn := b.field(n, "function"); fn != nil && b.kind(fn) != "call_expression" {
			b.call(n)
		}
	}
	if infer != nil {
		infer.init = b.expression(value)
	}
}
