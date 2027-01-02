package lexical

import (
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Macros have a separate namespace. Bind textual macro_rules! at the use
// site, before a later declaration can shadow it. Never bind foo! to fn foo.
const macroKey = "\x00macro:"
const macroUse = "\x00macroUse:"

func rustAttribute(n *ts.Node) *ts.Node {
	if n == nil || n.Kind() != "attribute_item" {
		return nil
	}
	return n.NamedChild(0)
}
func (b *builder) attribute(n *ts.Node, name string) *ts.Node {
	for prev := n.PrevNamedSibling(); prev != nil; prev = prev.PrevNamedSibling() {
		if prev.IsExtra() {
			continue
		}
		attr := rustAttribute(prev)
		if attr == nil {
			break
		}
		if b.text(attr.NamedChild(0)) == name {
			return attr
		}
	}
	return nil
}

func (b *builder) defineMacro(id *ts.Node, s *scope, export bool) {
	if id == nil {
		return
	}
	key := macroKey + b.text(id)
	t := binding{span: b.span(id)}
	b.declareBinding(s, key, t.span, t)
	b.reference(id, t)
	b.outline = append(b.outline, symbol{b.text(id) + "!", 12, t.span})
	if export {
		if _, exists := b.exports[key]; exists {
			b.exports[key] = binding{module: ambiguous}
		} else {
			b.exports[key] = t
		}
	}
}

// A single rule binding one ident to an item name has an explicit source
// position at the argument. Never evaluate arbitrary Rust or guess variants.
func (b *builder) generatedKind(n *ts.Node) int {
	if n.NamedChildCount() != 2 {
		return 0
	}
	rule := n.NamedChild(1)
	if rule.Kind() != "macro_rule" {
		return 0
	}
	left, right := rule.ChildByFieldName("left"), rule.ChildByFieldName("right")
	if left == nil || right == nil || left.NamedChildCount() != 1 {
		return 0
	}
	arg := left.NamedChild(0)
	if arg.Kind() != "token_binding_pattern" || b.text(arg.ChildByFieldName("type")) != "ident" {
		return 0
	}
	id := b.text(arg.ChildByFieldName("name"))
	for i := uint(1); i < right.ChildCount(); i++ {
		if right.Child(i).Kind() == "metavariable" && b.text(right.Child(i)) == id {
			switch right.Child(i - 1).Kind() {
			case "fn":
				return 12
			case "struct":
				return 23
			case "enum":
				return 10
			}
		}
	}
	return 0
}
func (b *builder) macroCall(n *ts.Node, s *scope) {
	if n == nil {
		return
	}
	if n.Kind() == "scoped_identifier" {
		path, id := n.ChildByFieldName("path"), n.ChildByFieldName("name")
		b.module(path, b.text(path))
		b.reference(id, binding{module: b.text(path), name: macroKey + b.text(id)})
		return
	}
	name := b.text(n)
	if t, ok := s.lookup(macroKey + name); ok {
		b.reference(n, t)
		return
	}
	if t, ok := s.lookup(macroUse); ok {
		b.reference(n, binding{module: t.module, name: macroKey + name})
	}
}
func (b *builder) rustMacro(n *ts.Node, s *scope) bool {
	switch n.Kind() {
	case "macro_definition":
		id := n.ChildByFieldName("name")
		if id == nil {
			return true
		}
		b.defineMacro(id, s, s == b.top)
		if b.generators == nil {
			b.generators = map[protocol.Range]int{}
		}
		b.generators[b.span(id)] = b.generatedKind(n)
		return true
	case "macro_invocation":
		macro := n.ChildByFieldName("macro")
		b.macroCall(macro, s)
		args := n.NamedChild(1)
		if args == nil {
			return true
		}
		if t, ok := s.lookup(macroKey + b.text(macro)); ok && t.module == "" && args.NamedChildCount() == 1 && args.NamedChild(0).Kind() == "identifier" {
			if kind := b.generators[t.span]; kind != 0 {
				arg := args.NamedChild(0)
				exp := ""
				if s == b.top {
					exp = b.text(arg)
				}
				b.define(arg, s, kind, exp)
				return true
			}
		}
		b.rust(args, s)
		return true
	case "attribute_item":
		a := rustAttribute(n)
		if a == nil {
			return true
		}
		id := a.NamedChild(0)
		if b.text(id) == "derive" {
			if args := a.ChildByFieldName("arguments"); args != nil {
				for i := uint(0); i < args.NamedChildCount(); i++ {
					b.macroCall(args.NamedChild(i), s)
				}
			}
		} else {
			b.macroCall(id, s)
		}
		return true
	case "struct_item", "enum_item":
		if attr := b.attribute(n, "derive"); attr != nil {
			args := attr.ChildByFieldName("arguments")
			if args != nil && args.NamedChildCount() == 1 {
				if t, ok := s.lookup(macroKey + b.text(args.NamedChild(0))); ok && t.module != "" {
					s.put("\x00derive:"+b.text(n.ChildByFieldName("name")), t)
				}
			}
		}
	case "function_item":
		id := n.ChildByFieldName("name")
		if a := b.attribute(n, "proc_macro_derive"); a != nil {
			if args := a.ChildByFieldName("arguments"); args != nil && args.NamedChildCount() > 0 {
				key := macroKey + b.text(args.NamedChild(0))
				b.exports[key] = binding{span: b.span(id)}
				b.literalImpl(n, key)
				b.reference(args.NamedChild(0), b.exports[key])
			}
		} else if b.attribute(n, "proc_macro") != nil || b.attribute(n, "proc_macro_attribute") != nil {
			b.defineMacro(id, s, true)
		}
	case "mod_item":
		if b.attribute(n, "macro_use") != nil && n.ChildByFieldName("body") == nil {
			prev, _ := s.lookup(macroUse)
			s.put(macroUse, binding{module: macroUse + b.text(n.ChildByFieldName("name")) + "\x00" + strings.TrimPrefix(prev.module, macroUse)})
		}
	}
	return false
}

// Cargo paths are hints only. modulePath still requires a known file in the
// same authorized root. Do not invoke Cargo, build scripts, or proc macros.
func (idx *Index) Cargo(path string, data []byte) {
	dir := filepath.Dir(path)
	delete(idx.crates, dir)
	var manifest struct {
		Dependencies map[string]any `toml:"dependencies"`
	}
	if toml.Unmarshal(data, &manifest) != nil {
		return
	}
	if idx.crates == nil {
		idx.crates = map[string]map[string]string{}
	}
	deps := map[string]string{}
	for name, dep := range manifest.Dependencies {
		if table, ok := dep.(map[string]any); ok {
			if path, ok := table["path"].(string); ok && path != "" && !filepath.IsAbs(path) {
				deps[strings.ReplaceAll(name, "-", "_")] = filepath.Join(dir, path, "src")
			}
		}
	}
	idx.crates[dir] = deps
}
func (idx *Index) cargoPath(dir, spec string) string {
	for {
		if deps, ok := idx.crates[dir]; ok {
			return deps[spec]
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
		dir = filepath.Dir(dir)
	}
}

// A derive that unconditionally returns a literal TokenStream exposes real
// source spans for its inherent methods. Reject computed strings, escaping,
// trait impls and ambiguous bodies. This is not an interpreter for proc macros.
func (b *builder) literalImpl(fn *ts.Node, key string) {
	body := fn.ChildByFieldName("body")
	if body == nil || body.NamedChildCount() != 1 {
		return
	}
	expr := body.NamedChild(0)
	for _, method := range []string{"unwrap", "parse"} {
		if expr == nil || expr.Kind() != "call_expression" {
			return
		}
		call, args := expr.ChildByFieldName("function"), expr.ChildByFieldName("arguments")
		if call == nil || call.Kind() != "field_expression" || args == nil || args.NamedChildCount() != 0 || b.text(call.ChildByFieldName("field")) != method {
			return
		}
		expr = call.ChildByFieldName("value")
	}
	if expr == nil || expr.Kind() != "string_literal" || expr.NamedChildCount() != 1 {
		return
	}
	content := expr.NamedChild(0)
	if content.Kind() != "string_content" {
		return
	}
	src := b.src[content.StartByte():content.EndByte()]
	parser := ts.NewParser()
	defer parser.Close()
	if parser.SetLanguage(Grammar("derive.rs")) != nil {
		return
	}
	tree := syntax.Parse(parser, src)
	if tree == nil {
		return
	}
	defer tree.Close()
	root := tree.RootNode()
	if root.HasError() || root.NamedChildCount() != 1 {
		return
	}
	impl := root.NamedChild(0)
	if impl.Kind() != "impl_item" || impl.ChildByFieldName("trait") != nil {
		return
	}
	typ, block := impl.ChildByFieldName("type"), impl.ChildByFieldName("body")
	if typ == nil || typ.Kind() != "type_identifier" || block == nil {
		return
	}
	pos := func(pt ts.Point, off uint) protocol.Position {
		if pt.Row == 0 {
			pt.Column += content.StartPosition().Column
		}
		pt.Row += content.StartPosition().Row
		return b.point(pt, content.StartByte()+off)
	}
	for i := uint(0); i < block.NamedChildCount(); i++ {
		m := block.NamedChild(i)
		id := m.ChildByFieldName("name")
		if m.Kind() != "function_item" || id == nil || rustAttribute(m.PrevNamedSibling()) != nil {
			continue
		}
		dst := binding{span: protocol.Range{Start: pos(id.StartPosition(), id.StartByte()), End: pos(id.EndPosition(), id.EndByte())}}
		name := key + "::" + typ.Utf8Text(src) + "::" + id.Utf8Text(src)
		if _, exists := b.exports[name]; exists {
			b.exports[name] = binding{module: ambiguous}
			continue
		}
		b.exports[name] = dst
		b.refs = append(b.refs, ref{span: dst.span, target: dst})
	}
}
