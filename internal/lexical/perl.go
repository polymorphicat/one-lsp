package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Perl variables are lexical from their declaration onwards. Package subs,
// in contrast, are visible to earlier calls after compilation. Only the
// latter need a second pass. No syntax nodes survive the scan.
type perlScan struct {
	*builder
	loaded   map[string]bool
	aliases  map[string]binding
	exporter map[string]bool
	lists    map[string][]perlWord
	calls    []perlCall
}

type perlCall struct {
	span     protocol.Range
	key      string
	imported binding
}

func (b *builder) scanPerl(root *ts.Node) {
	p := perlScan{
		builder: b, loaded: make(map[string]bool), aliases: make(map[string]binding),
		exporter: make(map[string]bool), lists: make(map[string][]perlWord),
	}
	p.walk(root, b.top, "main")
	p.publish()
	for _, call := range p.calls {
		t := call.imported
		if local, ok := b.top.names[call.key]; ok {
			if t.module != "" {
				continue // Both a local declaration and a possible import.
			}
			t = local
		} else if t.module == "" {
			continue
		}
		if t.module != ambiguous {
			b.refs = append(b.refs, ref{call.span, t})
		}
	}
}

// The syntax tree represents a qualified sub name as one token. Limit
// splitting to simple ASCII names so offsets also count UTF-16 units.
func perlName(raw string, span protocol.Range) (owner, name string, leaf protocol.Range) {
	name, leaf = raw, span
	if i := strings.LastIndex(raw, "::"); i >= 0 {
		owner, name = raw[:i], raw[i+2:]
		if !perlPackage(owner) {
			return "", "", span
		}
		leaf.Start.Character += uint32(i + 2)
	}
	if !macroIdentifier(name) {
		return "", "", span
	}
	return owner, name, leaf
}

func (p *perlScan) declare(key, name, owner string, span protocol.Range, kind int) {
	t := binding{span: span}
	p.refs = append(p.refs, ref{span, t})
	if _, exists := p.top.names[key]; exists {
		t = binding{module: ambiguous}
	}
	p.declareBinding(p.top, key, span, t)
	item := symbol{name, kind, span}
	if owner == "" || owner == "main" {
		p.outline = append(p.outline, item)
	} else {
		p.addMember(owner, item)
	}
	if kind == 4 {
		p.exports[key] = t
	}
}

func (p *perlScan) sub(n *ts.Node, s *scope, pkg string) {
	id, body := n.ChildByFieldName("name"), n.ChildByFieldName("body")
	if body == nil {
		return
	}
	if id != nil && !id.IsMissing() {
		owner, name, leaf := perlName(p.text(id), p.span(id))
		if name != "" {
			if n.Child(0).Kind() == "my" {
				// A lexical sub is private, including inside a package.
				p.defineKey(id, s, 12, "&"+name, "")
			} else {
				if owner == "" {
					owner = pkg
				}
				if owner != "" {
					p.declare(owner+"."+name, name, owner, leaf, 12)
				}
			}
		}
	}
	args := &scope{parent: s}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		if child := n.NamedChild(i); child.Kind() == "signature" {
			for j, size := uint(0), child.NamedChildCount(); j < size; j++ {
				param := child.NamedChild(j)
				p.walk(param.ChildByFieldName("default"), args, pkg)
				p.variable(param.NamedChild(0), args, true)
			}
		}
	}
	p.walk(body, args, pkg)
}

func (p *perlScan) packageUse(span protocol.Range, name string) {
	call := perlCall{span: span, key: name}
	if p.loaded[name] {
		call.imported = binding{module: name, name: name}
	}
	p.calls = append(p.calls, call)
}

func (p *perlScan) function(n *ts.Node, s *scope, pkg, receiver string) {
	id := n
	if child := n.NamedChild(0); child != nil && child.Kind() == "varname" {
		id = child // &name and \&name
	}
	span := p.span(id)
	owner, name, leaf := perlName(p.text(id), span)
	if name == "" {
		return
	}
	explicit := receiver != "" || owner != ""
	switch {
	case receiver != "":
		if owner != "" {
			return
		}
		owner = receiver
	case owner != "":
		span.End.Character = span.Start.Character + uint32(len(owner))
		p.packageUse(span, owner)
	default:
		owner = pkg
	}
	if owner == "" {
		return
	}
	p.uses = append(p.uses, use{span: leaf, scope: s, name: owner, member: name})
	if n.Kind() == "bareword" {
		return // A completion prefix alone is not evidence of a call.
	}
	key := owner + "." + name
	call := perlCall{span: leaf, key: key}
	if !explicit {
		if t, ok := s.lookup("&" + name); ok {
			p.refs = append(p.refs, ref{leaf, t})
			return
		}
		call.imported = p.aliases[key]
	} else if p.loaded[owner] {
		call.imported = binding{module: owner, name: key}
	}
	p.calls = append(p.calls, call)
}

// $item, @item and %item can all be different lexicals. The brackets,
// not the sigil, determine the binding of $item[0] and $item{key}.
func (p *perlScan) variable(n *ts.Node, s *scope, declare bool) {
	if n == nil || n.IsMissing() {
		return
	}
	var sigil string
	switch n.Kind() {
	case "scalar":
		sigil = "$"
	case "array", "arraylen":
		sigil = "@"
	case "hash":
		sigil = "%"
	case "container_variable", "slice_container_variable":
		sigil = "@"
		if n.Parent().ChildByFieldName("hash") != nil {
			sigil = "%"
		}
	default:
		return
	}
	id := n.NamedChild(0)
	if id == nil || id.Kind() != "varname" || !macroIdentifier(p.text(id)) {
		return
	}
	key := sigil + p.text(id)
	if declare {
		p.defineKey(n, s, 13, key, "")
		return
	}
	p.use(n, s, sigil, "")
	if t, ok := s.lookup(key); ok {
		p.reference(n, t)
	}
}

func (p *perlScan) loop(n *ts.Node, s *scope, pkg string) {
	// The iteration list still sees the outer variable.
	p.walk(n.ChildByFieldName("list"), s, pkg)
	loop := &scope{parent: s}
	declare := false
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		child := n.Child(i)
		switch child.Kind() {
		case "my", "our":
			declare = true
		case "scalar":
			if field := n.FieldNameForChild(uint32(i)); field == "variable" || field == "variables" {
				p.variable(child, loop, declare)
			}
		}
	}
	p.walk(n.ChildByFieldName("block"), loop, pkg)
	p.walk(n.ChildByFieldName("continue"), loop, pkg)
}

func (p *perlScan) walk(n *ts.Node, s *scope, pkg string) {
	if n == nil || n.IsMissing() || n.IsError() {
		return
	}
	switch n.Kind() {
	case "comment", "pod", "data_section", "string_literal", "quoted_word_list", "class_statement", "role_statement", "method_declaration_statement":
		return
	case "block", "block_statement", "conditional_statement", "loop_statement", "cstyle_for_statement", "elsif":
		s = &scope{parent: s}
	case "for_statement":
		p.loop(n, s, pkg)
		return
	case "subroutine_declaration_statement", "anonymous_subroutine_expression":
		p.sub(n, s, pkg)
		return
	case "use_statement", "require_expression":
		if p.load(n, pkg) {
			return
		}
	case "assignment_expression":
		left := n.ChildByFieldName("left")
		if left != nil && left.Kind() == "variable_declaration" {
			// In my $x = $x the initializer refers to the previous $x.
			right := n.ChildByFieldName("right")
			// In a parenthesized assignment the grammar labels the
			// anonymous opening parenthesis as the first right-hand node.
			if right != nil && right.Kind() == "(" {
				right = right.NextNamedSibling()
				for right != nil && right.Kind() == "comment" {
					right = right.NextNamedSibling()
				}
			}
			p.walk(right, s, pkg)
			p.exportList(n, left, right, pkg)
			p.walk(left, s, pkg)
			return
		}
	case "variable_declaration":
		for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
			p.variable(n.NamedChild(i), s, true)
		}
		return
	case "scalar", "array", "hash", "arraylen", "container_variable", "slice_container_variable":
		if n.Kind() == "array" || n.Kind() == "arraylen" || n.Kind() == "container_variable" || n.Kind() == "slice_container_variable" {
			p.checkExportUse(n, pkg)
		}
		p.variable(n, s, false)
	case "function":
		p.function(n, s, pkg, "")
	case "bareword":
		switch n.Parent().Kind() {
		case "expression_statement", "assignment_expression", "return_expression":
			p.function(n, s, pkg, "")
		}
	case "method_call_expression":
		inv, method := n.ChildByFieldName("invocant"), n.ChildByFieldName("method")
		if inv != nil && inv.Kind() == "bareword" && method != nil {
			if owner := p.text(inv); perlPackage(owner) && owner != "SUPER" {
				p.packageUse(p.span(inv), owner)
				p.function(method, s, pkg, owner)
			}
		}
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		child := n.NamedChild(i)
		if child.Kind() != "package_statement" {
			p.walk(child, s, pkg)
			continue
		}
		// A semicolon changes the current package for subsequent siblings.
		// A braced package changes it only inside its own block.
		id := child.ChildByFieldName("name")
		name := p.text(id)
		if perlPackage(name) {
			p.declare(name, name, "", p.span(id), 4)
		} else {
			name = ""
		}
		last := child.NamedChild(child.NamedChildCount() - 1)
		if last != nil && last.Kind() == "block" {
			p.walk(last, s, name)
		} else {
			pkg = name
		}
	}
}
