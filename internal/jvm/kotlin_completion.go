package jvm

import "strings"

// Only the temporary completion tree synthesizes lambda locals. Guesses
// about the implicit parameter of a standard-library call must never become
// rename targets or escape the lambda.
func (b *builder) kotlinLambdaParameter(n *node, owner string) {
	parent := n.Parent()
	if parent == nil || b.kind(parent) != "annotated_lambda" {
		return
	}
	call := parent.Parent()
	if call == nil || b.kind(call) != "call_expression" {
		return
	}
	callee := b.expression(call)
	if callee == nil || callee.receiver == nil || b.imports[callee.name] != "" {
		return
	}
	var init *reference
	switch callee.name {
	case "let", "also":
		init = callee.receiver
	case "first", "firstOrNull", "last", "lastOrNull", "single", "singleOrNull",
		"find", "findLast", "map", "mapNotNull", "filter", "filterNot", "forEach",
		"sortedBy", "sortedByDescending", "any", "all", "none", "count":
		init = &reference{name: "<element>", receiver: callee.receiver, qualified: true}
	default:
		return
	}
	if params := child(n, "lambda_parameters"); params != nil {
		v := child(params, "variable_declaration")
		if v == nil || params.NamedChildCount() != 1 {
			return
		}
		if s := b.declare(v, child(v, "identifier"), owner, variable, n); s != nil {
			s.setType(b.text(child(v, "user_type", "nullable_type")))
			if s.typ == "" {
				s.init = init
			}
		}
	} else {
		span := b.span(n)
		b.symbols = append(b.symbols, &symbol{
			file: b.file, owner: owner, name: "it", kind: variable, local: true,
			scope: span, selection: Range{Start: span.Start, End: span.Start},
			init: init, signature: "it",
		})
	}
}

// Resolve explicit declarations first. If the default-imported stdlib
// is not indexed, a handful of operations preserve their input type or
// extract an element of an explicitly typed collection.
func (idx *Index) kotlinBuiltinResult(f *file, r *reference, depth int) string {
	if f.imports[r.name] != "" {
		return ""
	}
	switch r.name {
	case "checkNotNull", "requireNotNull":
		if !r.qualified && (r.arity() == 1 || r.arity() == 2) {
			return idx.receiver(f, r.arguments[0].ref, depth+1)
		}
	case "apply", "also", "takeIf", "takeUnless":
		if r.arity() == 1 && r.arguments[0].literal == "Function" {
			return idx.receiver(f, r.receiver, depth+1)
		}
	case "first", "firstOrNull", "last", "lastOrNull", "single", "singleOrNull", "find", "findLast":
		if r.arity() == 1 || r.arity() == 0 && r.name != "find" && r.name != "findLast" {
			return idx.kotlinElement(f, r.receiver, false, depth+1)
		}
	case "get", "getOrNull":
		if r.arity() == 1 {
			return idx.kotlinElement(f, r.receiver, true, depth+1)
		}
	}
	return ""
}

// Follow inferred locals back to the declared result. The element's
// imports belong to that declaration, which can be in a different file.
func (idx *Index) kotlinElement(f *file, r *reference, indexed bool, depth int) string {
	for ; r != nil && depth < maxDepth; depth++ {
		matches := idx.resolve(f, r, depth+1)
		if len(matches) != 1 {
			return ""
		}
		s := matches[0]
		if s.typ == "" {
			f, r = s.file, s.init
			continue
		}
		typ := s.typ
		paths := idx.paths(s.file, typ)
		if len(paths) > 1 || len(paths) == 1 && !strings.Contains(paths[0], ".") {
			return ""
		}
		if len(paths) == 1 {
			typ = paths[0]
		}
		pkg, name := split(typ)
		if pkg != "" && pkg != "kotlin.collections" && pkg != "kotlin.sequences" && pkg != "kotlin" && pkg != "java.util" {
			return ""
		}
		slot := 0
		switch name {
		case "Array", "List", "MutableList", "ArrayList":
		case "Map", "MutableMap", "HashMap":
			if !indexed {
				return ""
			}
			slot = 1
		case "Set", "MutableSet", "Collection", "MutableCollection", "Iterable", "Sequence":
			if indexed {
				return ""
			}
		default:
			return ""
		}
		return idx.typePath(s.file, s.typeArgument(slot), true)
	}
	return ""
}

func (c *completionList) kotlinTextExtensions(owner string) {
	if owner != "kotlin.String" && owner != "kotlin.CharSequence" {
		return
	}
	for _, name := range []string{"isNullOrBlank", "isNullOrEmpty", "isBlank", "isNotBlank", "isNotEmpty", "isEmpty"} {
		receiver := "CharSequence"
		if strings.HasPrefix(name, "isNull") {
			receiver += "?"
		}
		c.add(name, &symbol{file: c.from, name: name, kind: function, signature: "fun " + receiver + "." + name + "(): Boolean"})
	}
}
