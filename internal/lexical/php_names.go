package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) phpImports(n *ts.Node, s *scope) {
	prefix := ""
	clauses := n
	if group := n.ChildByFieldName("body"); group != nil {
		clauses = group
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c.Kind() == "namespace_name" {
				prefix = namespaceName(b.text(c)) + "."
				break
			}
		}
	}
	for i := uint(0); i < clauses.NamedChildCount(); i++ {
		c := clauses.NamedChild(i)
		if c.Kind() != "namespace_use_clause" || c.NamedChildCount() == 0 {
			continue
		}
		kind := c.ChildByFieldName("type")
		if kind == nil {
			kind = n.ChildByFieldName("type")
		}
		key := ""
		switch strings.ToLower(b.text(kind)) {
		case "function":
			key = phpFunction
		case "const":
			continue
		}
		path := c.NamedChild(0)
		t := binding{module: qualified, name: key + prefix + namespaceName(b.text(path))}
		b.reference(path, t)
		name := lookupName("php", t.name)
		if alias := c.ChildByFieldName("alias"); alias != nil {
			name = b.text(alias)
			b.declareBinding(s, key+name, b.span(alias), t)
			b.reference(alias, t)
		} else {
			s.put(key+name, t)
		}
		// Imported aliases are case-insensitive even when the local
		// namespace contains an exact spelling of a different class.
		index := phpAlias + key + strings.ToLower(name)
		if _, duplicate := s.names[index]; duplicate {
			t = binding{module: ambiguous}
		}
		s.put(index, t)
	}
}

// PHP has separate function and class import tables. Keep the function tag
// outside the final dotted name used to select on-demand candidates.
const phpFunction = "\x00phpFunction."
const phpAlias = "\x00phpAlias:"

func (b *builder) phpName(n *ts.Node, s *scope) {
	if n.Kind() == "variable_name" {
		b.use(n, s, b.text(n), "")
		return
	}
	parent := n.Parent()
	if parent == nil {
		return
	}
	switch parent.Kind() {
	case "named_type", "base_clause", "class_interface_clause", "use_declaration", "scoped_call_expression", "object_creation_expression", "attribute":
	case "class_constant_access_expression", "scoped_property_access_expression":
		if parent.NamedChild(0).Id() != n.Id() {
			return
		}
	case "binary_expression":
		if !strings.EqualFold(b.text(parent.ChildByFieldName("operator")), "instanceof") {
			return
		}
	default:
		// A bare identifier may be a constant. Preserve the scope for
		// completion, without inventing a class reference.
		b.use(n, s, "", "")
		return
	}
	b.use(n, s, b.text(n), "")
}

func (p *phpFile) function(span protocol.Range) bool {
	sig, ok := p.signatures[span]
	return ok && !sig.method
}

func (b *builder) bindPHP(u use) (binding, bool) {
	if strings.HasPrefix(u.name, "$") {
		return u.scope.lookup(u.name)
	}
	ns, _ := u.scope.lookup(phpNamespace)
	if raw, ok := strings.CutPrefix(u.name, phpFunction); ok {
		if !strings.Contains(raw, "\\") {
			if alias, ok := u.scope.lookup(phpAlias + phpFunction + strings.ToLower(raw)); ok {
				return alias, true
			}
			if ns.name == "" {
				if local, ok := u.scope.lookup(raw); ok && local.module == "" && b.php.function(local.span) {
					return local, true
				}
				return binding{module: included, name: raw}, true
			}
			return binding{module: qualified, name: phpFunction + ns.name + raw}, true
		}
		name := phpClass(raw, u.scope, ns.name)
		return binding{module: qualified, name: phpFunction + name}, name != ""
	}
	owner, _ := u.scope.lookup(phpOwner)
	name := phpResult(u.name, u.scope, ns.name, owner.name)
	if name == "static" {
		name = owner.name
	}
	return binding{module: qualified, name: name}, name != ""
}

func (idx *Index) phpTarget(f *file, name string) protocol.Location {
	if key, ok := strings.CutPrefix(name, phpInstance); ok {
		return idx.phpMethod(f, key, nil)
	}
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	key, function := strings.CutPrefix(name, phpFunction)
	loc, unique := idx.memberAt(f, root, key, protocol.Location{})
	if !unique || loc.URI == "" {
		return protocol.Location{}
	}
	decl := idx.files[protocol.FilePath(loc.URI)]
	if decl != nil && decl.php != nil {
		if function && decl.php.function(loc.Range) || !function && decl.php.types[key] != nil {
			return loc
		}
	}
	return protocol.Location{}
}
