package lexical

import (
	"slices"
	"strings"
)

// A plain using declaration may name a visible record or a single-type
// specialization of its primary template. Resolve at the declaration,
// not in the namespace of the caller. Stop at pointers and alias chains.
func (q *cppMemberLookup) recordBehindAlias(alias cppRecord) cppRecord {
	node, u := alias.node, alias.u
	if node.Parent() == nil || node.HasError() {
		return cppRecord{}
	}
	switch node.Parent().Kind() {
	case "translation_unit", "declaration_list", "preproc_ifdef", "preproc_if":
	default:
		return cppRecord{}
	}
	desc := node.ChildByFieldName("type")
	if desc == nil || desc.NamedChildCount() != 1 {
		return cppRecord{}
	}
	t := desc.ChildByFieldName("type")
	leaf := t
	for leaf != nil && leaf.Kind() == "qualified_identifier" {
		leaf = leaf.ChildByFieldName("name")
	}
	if leaf == nil || leaf.Kind() != "type_identifier" && leaf.Kind() != "template_type" {
		return cppRecord{}
	}
	name := u.text(t)
	template := leaf.Kind() == "template_type"
	if template {
		args := leaf.ChildByFieldName("arguments")
		if args == nil || args.NamedChildCount() != 1 || args.NamedChild(0).Kind() != "type_descriptor" {
			return cppRecord{}
		}
		name = string(u.src[t.StartByte():args.StartByte()])
	}
	if strings.HasPrefix(name, "::") {
		name = name[2:]
	} else {
		name = alias.ns + name
	}
	if len(name) > 512 || strings.Contains(name, "<") || !q.collectRecords(name) {
		return cppRecord{}
	}
	target := q.record(name)
	if target.node == nil || target.node.Kind() == "alias_declaration" || target.node.Parent() == nil {
		return cppRecord{}
	}
	outer := target.node.Parent()
	if (outer.Kind() == "template_declaration") != template || template && target.u.templateParameter(outer) == "" {
		return cppRecord{}
	}
	if target.u.file == u.file {
		if target.node.StartByte() >= node.StartByte() {
			return cppRecord{}
		}
	} else {
		included := q.walkHeaders(u.file, u.visibleImports(u.span(node).Start), true)
		if !slices.Contains(included, target.u.file) {
			return cppRecord{}
		}
	}
	return target
}
