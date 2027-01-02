package lexical

import (
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// A constructor call can infer an instance only while no visible file
// overrides Class.new. Keep the distinction from self calls in the cache.
const rubyConstructed = "\x00new:"

func rubyReceiver(key string) (string, string) {
	name, constructed := strings.CutPrefix(key, rubyConstructed)
	if !constructed {
		return key, ""
	}
	owner, _, _ := strings.Cut(name, "#.")
	return name, owner + ".new"
}

// A Ruby method starts a fresh local scope. Its constant lookup still follows
// the surrounding module declarations, even inside a block or a class method.
type rubyScan struct {
	*builder
	outer     *rubyScan
	owner     string
	self      string
	constants map[string]bool
	singleton bool
	inMethod  bool
	required  protocol.Range
	instances map[protocol.Range]string
}

func (b *builder) scanRuby(root *ts.Node) {
	scan := rubyScan{builder: b, self: "#.", instances: make(map[protocol.Range]string)}
	scan.walk(root, b.top)
	// A method can call a later declaration. Resolve names with no visible
	// imports here, preserving the source order already used for local reads.
	out := b.refs[:0]
	for _, r := range b.refs {
		if r.target.module == included && r.target.span == (protocol.Range{}) {
			key, constructor := rubyReceiver(r.target.name)
			t, ok := b.exports[key]
			_, overridden := b.exports[constructor]
			if !ok || t.module != "" || overridden {
				continue
			}
			r.target = t
		}
		out = append(out, r)
	}
	b.refs = out
}

// Keep the qualifier in the key. A.draw, A#draw and a top-level draw are
// different declarations. The trailing dot separates the final spelling for
// the shared include and reference filters.
func (b *rubyScan) declare(id *ts.Node, key, container string, kind int) {
	if id == nil || id.IsMissing() || key == "" {
		return
	}
	span := b.span(id)
	t := binding{span: span}
	b.reference(id, t)
	if _, exists := b.exports[key]; exists {
		t = binding{module: ambiguous}
	}
	b.exports[key] = t
	b.declareBinding(b.top, key, span, t)
	item := symbol{b.text(id), kind, span}
	if container == "" {
		b.outline = append(b.outline, item)
	} else {
		b.addMember(strings.ReplaceAll(container, ".", "::"), item)
	}
}

func (b *rubyScan) read(id *ts.Node, key string) {
	name, _ := rubyReceiver(key)
	if _, known := b.exports[name]; !known && !b.inMethod && b.required == (protocol.Range{}) {
		return
	}
	b.reference(id, binding{module: included, name: key, span: b.required})
}

// Only a literal, unconditional require_relative is relative to this file.
// The path stays unresolved until the session supplies its current manifest.
func (b *rubyScan) require(n, args *ts.Node) bool {
	if n.HasError() || n.Parent().Kind() != "program" || args == nil || args.NamedChildCount() != 1 || n.ChildByFieldName("block") != nil {
		return false
	}
	arg := args.NamedChild(0)
	if arg.Kind() != "string" || arg.NamedChildCount() != 1 || arg.NamedChild(0).Kind() != "string_content" {
		return false
	}
	raw := b.text(arg)
	if len(raw) < 3 || raw[0] != raw[len(raw)-1] || (raw[0] != '"' && raw[0] != '\'') {
		return false
	}
	spec := raw[1 : len(raw)-1]
	if strings.ContainsAny(spec, "\x00\r\n\\") || filepath.IsAbs(spec) || strings.HasSuffix(spec, "/") {
		return false
	}
	if !strings.HasSuffix(spec, ".rb") {
		spec += ".rb"
	}
	b.module(arg, spec)
	b.required = b.span(arg)
	return true
}

// Keep lexical nesting for constants that can be defined in another file.
// A.B declared as class A::B does not introduce A into Module.nesting.
func (b *rubyScan) constantPrefix(name string) string {
	var outer strings.Builder
	for env := b; env != nil && env.owner != ""; env = env.outer {
		if _, ok := b.exports[env.owner+"."+name]; ok || b.inMethod && env.constants[name] {
			if outer.Len() == 0 {
				return env.owner + "."
			}
			outer.WriteString(env.owner)
			outer.WriteByte(0)
			break
		}
		if b.required != (protocol.Range{}) {
			outer.WriteString(env.owner)
			outer.WriteByte(0)
		}
	}
	return outer.String()
}

func (b *rubyScan) constant(n *ts.Node, s *scope, kind int) string {
	if n == nil || n.IsMissing() {
		return ""
	}
	var prefix string
	id := n
	switch n.Kind() {
	case "constant":
		if kind != 0 {
			if b.owner != "" {
				prefix = b.owner + "."
			}
		} else {
			prefix = b.constantPrefix(b.text(id))
		}
	case "scope_resolution":
		id = n.ChildByFieldName("name")
		if id == nil || id.IsMissing() {
			return ""
		}
		// A missing scope in ::Ink means the root. An expression to the
		// left of :: must itself be a statically named constant.
		if left := n.ChildByFieldName("scope"); left != nil {
			if left.Kind() != "constant" && left.Kind() != "scope_resolution" {
				b.walk(left, s)
				return ""
			}
			prefix = b.constant(left, s, 0)
			if prefix == "" {
				return ""
			}
		}
	default:
		return ""
	}
	key := prefix + b.text(id)
	if kind != 0 {
		if strings.ContainsRune(prefix, 0) {
			return "" // A declaration needs a proven namespace.
		}
		b.declare(id, key, strings.TrimSuffix(prefix, "."), kind)
	} else {
		b.use(id, s, prefix, b.text(id))
		b.read(id, key)
	}
	return key + "."
}

// A method body can run after the rest of its lexical module has loaded.
// Collect only the direct constants, without adding any declarations twice.
func (b *rubyScan) directConstants(body *ts.Node) map[string]bool {
	var names map[string]bool
	if body == nil {
		return nil
	}
	for i, count := uint(0), body.NamedChildCount(); i < count; i++ {
		child := body.NamedChild(i)
		var id *ts.Node
		switch child.Kind() {
		case "class", "module":
			id = child.ChildByFieldName("name")
		case "assignment":
			id = child.ChildByFieldName("left")
		}
		if id != nil && id.Kind() == "constant" {
			if names == nil {
				names = map[string]bool{}
			}
			names[b.text(id)] = true
		}
	}
	return names
}

// Defs inside conditional statements or dynamically evaluated blocks have
// no proven owner. A direct visibility modifier can wrap an ordinary def.
func (b *rubyScan) directDeclaration(n *ts.Node) bool {
	parent := n.Parent()
	if parent != nil && parent.Kind() == "argument_list" {
		call := parent.Parent()
		if call == nil || call.Kind() != "call" || call.ChildByFieldName("receiver") != nil {
			return false
		}
		switch b.text(call.ChildByFieldName("method")) {
		case "private", "protected", "public", "private_class_method":
			parent = call.Parent()
		}
	}
	if parent == nil {
		return false
	}
	if parent.Kind() == "program" {
		return true
	}
	if parent.Kind() == "body_statement" {
		if owner := parent.Parent(); owner != nil {
			switch owner.Kind() {
			case "class", "module", "singleton_class":
				return true
			}
		}
	}
	return false
}

func (b *rubyScan) namespace(n *ts.Node, s *scope) {
	if b.inMethod || !b.directDeclaration(n) {
		return
	}
	nested := *b
	if n.Kind() == "singleton_class" {
		if b.owner == "" || b.singleton || b.text(n.ChildByFieldName("value")) != "self" {
			return
		}
		nested.singleton = true
		nested.self = "" // self here is the singleton class itself.
	} else {
		kind := 2 // Module
		if n.Kind() == "class" {
			kind = 5
		}
		prefix := b.constant(n.ChildByFieldName("name"), s, kind)
		if prefix == "" {
			return
		}
		b.walk(n.ChildByFieldName("superclass"), s)
		nested.outer = b
		nested.owner = strings.TrimSuffix(prefix, ".")
		nested.self, nested.singleton = prefix, false
	}
	body := n.ChildByFieldName("body")
	nested.constants = b.directConstants(body)
	nested.walk(body, &scope{})
}

func (b *rubyScan) method(n *ts.Node, s *scope) {
	id := n.ChildByFieldName("name")
	if id == nil || id.IsMissing() || b.inMethod || !b.directDeclaration(n) {
		return
	}
	owner := b.owner
	receiver := owner + "#."
	if object := n.ChildByFieldName("object"); object != nil {
		switch object.Kind() {
		case "self":
			if owner == "" || b.singleton {
				return
			}
			receiver = owner + "."
		case "constant", "scope_resolution":
			receiver = b.constant(object, s, 0)
			if receiver == "" || strings.ContainsRune(receiver, 0) {
				return
			}
			owner = strings.TrimSuffix(receiver, ".")
		default:
			b.walk(object, s)
			return
		}
	} else if b.singleton {
		receiver = owner + "."
	}
	if id.Kind() == "identifier" {
		kind := 6 // Method
		if owner == "" {
			kind = 12
		}
		b.declare(id, receiver+b.text(id), owner, kind)
	}
	nested := *b
	nested.self, nested.inMethod = receiver, true
	locals := &scope{}
	nested.parameters(n.ChildByFieldName("parameters"), locals)
	nested.walk(n.ChildByFieldName("body"), locals)
}

func (b *rubyScan) call(n *ts.Node, s *scope) string {
	receiver, id := n.ChildByFieldName("receiver"), n.ChildByFieldName("method")
	args, block := n.ChildByFieldName("arguments"), n.ChildByFieldName("block")
	name := b.text(id)
	if receiver == nil && name == "require_relative" && b.require(n, args) {
		return ""
	}
	prefix := b.self
	if receiver != nil {
		prefix = b.walk(receiver, s)
	}
	if prefix != "" && id != nil && id.Kind() == "identifier" {
		member := ""
		if receiver != nil {
			member = name
		}
		b.use(id, s, prefix, member)
		b.read(id, prefix+name)
	}
	b.walk(args, s)
	b.walk(block, s)
	if name == "new" && prefix != "" && receiver != nil && (receiver.Kind() == "constant" || receiver.Kind() == "scope_resolution") {
		if _, overridden := b.exports[prefix+"new"]; !overridden {
			return rubyConstructed + strings.TrimSuffix(prefix, ".") + "#."
		}
	}
	return ""
}

// Return a receiver only for a named constant, self, or a directly observed
// constructor. Never search for a unique method spelling on an unknown object.
func (b *rubyScan) walk(n *ts.Node, s *scope) string {
	if n == nil || n.IsMissing() || n.IsError() {
		return ""
	}
	switch n.Kind() {
	case "class", "module", "singleton_class":
		b.namespace(n, s)
		return ""
	case "method", "singleton_method":
		b.method(n, s)
		return ""
	case "block", "do_block", "lambda":
		block := &scope{parent: s}
		b.parameters(n.ChildByFieldName("parameters"), block)
		b.walk(n.ChildByFieldName("body"), block)
		return ""
	case "assignment", "operator_assignment":
		b.assign(n, s)
		return ""
	case "for":
		b.write(n.ChildByFieldName("pattern"), s)
		b.walk(n.ChildByFieldName("value"), s)
		b.walk(n.ChildByFieldName("body"), s)
		return ""
	case "exception_variable":
		b.write(n.NamedChild(0), s)
		return ""
	case "call":
		return b.call(n, s)
	case "constant", "scope_resolution":
		return b.constant(n, s, 0)
	case "self":
		return b.self
	case "identifier":
		name := b.text(n)
		b.use(n, s, b.self, "")
		if t, ok := s.lookup(name); ok {
			b.reference(n, t)
			return b.instances[t.span]
		}
		if b.self != "" {
			b.read(n, b.self+name)
		}
		return ""
	case "instance_variable":
		if b.self != "" {
			b.read(n, b.self+b.text(n))
		}
		return ""
	case "alias", "undef", "setter", "comment", "simple_symbol", "uninterpreted":
		return ""
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		b.walk(n.NamedChild(i), s)
	}
	return ""
}
