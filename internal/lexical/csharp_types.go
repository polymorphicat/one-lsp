package lexical

import (
	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// C# permits both Item and Item<T> and a property named Item whose type
// is Item. A type position must never bind to a local, property or constructor.
func csDeclaredName(n *ts.Node, name string) string {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c.Kind() == "type_parameter_list" {
			return name + "`" + strconv.Itoa(int(c.NamedChildCount()))
		}
	}
	return name
}

func csGenericSuffix(args *ts.Node) string {
	if args == nil {
		return ""
	}
	arity := 1
	for i := uint(0); i < args.ChildCount(); i++ {
		if args.Child(i).Kind() == "," {
			arity++
		}
	}
	return "`" + strconv.Itoa(arity)
}

func (b *builder) csTypeParameters(n *ts.Node, s *scope) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		t := n.NamedChild(i)
		if t.Kind() != "type_parameter_list" {
			continue
		}
		for j := uint(0); j < t.NamedChildCount(); j++ {
			id := t.NamedChild(j).ChildByFieldName("name")
			if id == nil {
				continue
			}
			b.define(id, s, 26, "")
			s.put(csTypeUse+b.text(id), binding{span: b.span(id)})
		}
	}
}

func csIsType(n *ts.Node) bool {
	parent := n.Parent()
	if parent == nil {
		return false
	}
	switch parent.Kind() {
	case "base_list", "explicit_interface_specifier", "type_argument_list", "nullable_type", "array_type", "pointer_type", "type_parameter_constraints_clause":
		return true
	}
	for _, field := range []string{"type", "returns"} {
		if typ := parent.ChildByFieldName(field); typ != nil && typ.Id() == n.Id() {
			return true
		}
	}
	return false
}

func (b *builder) csTypeReference(n *ts.Node, s *scope, prefix string) string {
	if n == nil {
		return ""
	}
	name := ""
	if n.Kind() == "qualified_name" {
		name = b.csTypeReference(n.ChildByFieldName("qualifier"), s, prefix) + "."
		n = n.ChildByFieldName("name")
		if n == nil {
			return ""
		}
	}
	var suffix string
	if n.Kind() == "generic_name" {
		if args := n.NamedChild(1); args != nil {
			b.namespaced(args, s, prefix)
			suffix = csGenericSuffix(args)
		}
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "identifier" {
		return ""
	}
	if name == "" && suffix == "" {
		if param, ok := s.lookup(csTypeUse + b.text(n)); ok {
			b.reference(n, param)
			return ""
		}
		name = b.csTypeName(n, s)
	} else {
		name += b.text(n) + suffix
	}
	b.reference(n, binding{module: qualified, name: csTypeUse + strings.TrimSuffix(prefix, ".") + "\x00." + name})
	return name
}

// Multiple partial declarations share an owner for member lookup but
// there is no single declaration to return for a click on the type.
type csOwnerInfo struct {
	key      string
	typ      csType
	location protocol.Location
}

func (idx *Index) csDeclared(root, key string) (csOwnerInfo, bool) {
	var found csOwnerInfo
	for _, dep := range idx.qualified[key] {
		if dep.cs == nil || idx.root(dep.dir) != root {
			continue
		}
		t, ok := dep.cs.types[key]
		if !ok {
			continue
		}
		decl := dep.exports[key]
		if decl.module != "" || found.key != "" && !(t.partial && found.typ.partial) {
			return csOwnerInfo{}, true
		}
		if found.key != "" {
			found.location = protocol.Location{}
			continue
		}
		found = csOwnerInfo{key, t, protocol.Location{URI: dep.uri, Range: decl.span}}
	}
	return found, found.key != ""
}

// Resolve the type before looking for one of its members. Two imported
// classes with the same name are ambiguous even if only one has that member.
func (idx *Index) csFindOwner(f *file, scope, name string) csOwnerInfo {
	info := idx.csSearchOwner(f, scope, name)
	if !info.visibleFrom(scope) {
		return csOwnerInfo{}
	}
	parent := info.key
	for depth := 0; depth < 64; depth++ {
		dot := strings.LastIndexByte(parent, '.')
		if dot < 0 {
			break
		}
		parent = parent[:dot]
		outer, ok := idx.csDeclared(idx.root(f.dir), parent)
		if !ok {
			break
		}
		if outer.key == "" || !outer.visibleFrom(scope) {
			return csOwnerInfo{}
		}
	}
	return info
}

func (info csOwnerInfo) visibleFrom(scope string) bool {
	if !info.typ.restricted {
		return true
	}
	dot := strings.LastIndexByte(info.key, '.')
	return dot > 0 && (scope == info.key[:dot] || strings.HasPrefix(scope, info.key[:dot+1]))
}

func (idx *Index) csSearchOwner(f *file, scope, name string) csOwnerInfo {
	if f == nil || f.cs == nil || name == "" {
		return csOwnerInfo{}
	}
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return csOwnerInfo{}
	}
	if scope == "" && f.cs.namespace != ambiguous {
		scope = strings.TrimSuffix(f.cs.namespace, ".")
	}
	first, _, nested := strings.Cut(name, ".")
	for depth := 0; scope != "" && depth < 64; depth++ {
		if found, ok := idx.csDeclared(root, scope+"."+name); ok {
			return found
		}
		if nested {
			if _, ok := idx.csDeclared(root, scope+"."+first); ok {
				return csOwnerInfo{}
			}
		}
		last := strings.LastIndexByte(scope, '.')
		if last < 0 {
			break
		}
		scope = scope[:last]
	}
	var found csOwnerInfo
	var outer string
	for _, space := range f.spaces {
		if nested {
			if typ, ok := idx.csDeclared(root, space+first); ok {
				if typ.key == "" || outer != "" && outer != typ.key {
					return csOwnerInfo{}
				}
				outer = typ.key
			}
		}
		candidate, ok := idx.csDeclared(root, space+name)
		if !ok {
			continue
		}
		if candidate.key == "" || found.key != "" && candidate.key != found.key {
			return csOwnerInfo{}
		}
		found = candidate
	}
	if outer != "" && !strings.HasPrefix(found.key, outer+".") {
		return csOwnerInfo{}
	}
	return found
}
