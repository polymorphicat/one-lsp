package jvm

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Retain extractor positions, not the result of matching another file's
// constructor. The same disk scan can be used by windows with different
// versions of the case class or different type aliases.
type scalaPattern struct {
	constructor  string
	index, count int
	callback     bool
}

var scalaBrackets = strings.NewReplacer("[", "<", "]", ">")

func (b *builder) setScalaType(s *symbol, n *node) {
	raw := b.text(n)
	if strings.Contains(raw, "[") {
		raw = scalaBrackets.Replace(raw)
	}
	s.setType(raw)
}

// The first constructor parameter list is the shape extracted by an ordinary
// case class. A parameter's type variable need not match its field position.
func (b *builder) scalaConstructor(s *symbol, n *node) {
	if !childToken(n, "case") {
		return
	}
	if params := b.field(n, "type_parameters"); params != nil {
		var names []string
		for i := uint(0); i < params.NamedChildCount(); i++ {
			p := params.NamedChild(i)
			switch b.kind(p) {
			case "identifier":
				names = append(names, b.text(p))
			case "covariant_type_parameter", "contravariant_type_parameter":
				names = append(names, b.text(b.field(p, "name")))
			}
		}
		if len(names) > 0 {
			// Match symbol.setType's normalized type argument representation.
			s.typeArgs = strings.Join(names, ",") + ">"
		}
	}
	if fields := b.field(n, "class_parameters"); fields != nil {
		for i := uint(0); i < fields.NamedChildCount(); i++ {
			p := fields.NamedChild(i)
			if b.kind(p) == "class_parameter" {
				s.params = append(s.params, b.scalaType(b.field(p, "type")))
			}
		}
	}
}

func scalaVariable(name string) bool {
	first, _ := utf8.DecodeRuneInString(name)
	return unicode.IsLower(first) || first == '_' && len(name) > 1
}

func (b *builder) scalaCase(n *node, owner string) {
	pattern := b.field(n, "pattern")
	if pattern == nil {
		return
	}
	var scrutinee *node
	if block := n.Parent(); block != nil {
		if match := block.Parent(); match != nil && b.kind(match) == "match_expression" {
			scrutinee = b.field(match, "value")
		}
	}
	bind := func(id, input *node, shape scalaPattern) {
		var typ *node
		if id != nil && b.kind(id) == "typed_pattern" {
			typ = b.field(id, "type")
			id = b.field(id, "pattern")
		}
		// Uppercase and backtick identifiers are stable value patterns.
		if id == nil || b.kind(id) != "identifier" || !scalaVariable(b.text(id)) {
			return
		}
		s := b.declare(id, id, owner, variable, n)
		if s == nil {
			return
		}
		if typ != nil {
			b.setScalaType(s, typ)
		} else {
			s.init = b.expression(input)
		}
		if b.patterns == nil {
			b.patterns = make(map[*symbol]scalaPattern)
		}
		b.patterns[s] = shape
	}
	b.walkScalaPattern(pattern, scrutinee, scalaPattern{}, bind, 0)
}

func (b *builder) walkScalaPattern(n, input *node, shape scalaPattern, bind func(*node, *node, scalaPattern), depth int) {
	if n == nil || depth > maxDepth {
		return
	}
	switch b.kind(n) {
	case "capture_pattern":
		bind(b.field(n, "name"), input, shape)
		b.walkScalaPattern(b.field(n, "pattern"), input, shape, bind, depth+1)
	case "tuple_pattern":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			// Never infer a tuple element from the entire scrutinee.
			var part *node
			if input != nil && b.kind(input) == "tuple_expression" && input.NamedChildCount() == n.NamedChildCount() {
				part = input.NamedChild(i)
			}
			b.walkScalaPattern(child, part, scalaPattern{}, bind, depth+1)
		}
	case "case_class_pattern":
		name := b.scalaType(b.field(n, "type"))
		if name == "" {
			return
		}
		var args []*node
		for i := uint(0); i < n.ChildCount(); i++ {
			if arg := n.Child(i); arg.IsNamed() && !arg.IsExtra() && n.FieldNameForChild(uint32(i)) == "pattern" {
				args = append(args, arg)
			}
		}
		for i, arg := range args {
			b.walkScalaPattern(arg, input, scalaPattern{constructor: name, index: i, count: len(args)}, bind, depth+1)
		}
	default:
		bind(n, input, shape)
	}
}

// Index an untyped lambda parameter even if its expected type is unknown.
// It still shadows any outer binding of the same name.
func (b *builder) scalaLambda(n *node, owner string) {
	id := b.field(n, "parameters")
	if id == nil || b.kind(id) != "identifier" {
		return
	}
	s := b.declare(id, id, owner, variable, n)
	if s == nil {
		return
	}
	block := n.Parent()
	if block == nil || b.kind(block) != "block" || block.NamedChildCount() != 1 {
		return
	}
	call := block.Parent()
	if call == nil || b.kind(call) != "call_expression" {
		return
	}
	s.init = b.expression(b.field(call, "function"))
	if b.patterns == nil {
		b.patterns = make(map[*symbol]scalaPattern)
	}
	b.patterns[s] = scalaPattern{callback: true}
}

func (idx *Index) scalaTypeIn(s *symbol, name string, depth int) string {
	return idx.scalaReceiverType(&symbol{file: s.file, owner: s.owner, typ: name}, depth)
}

func (idx *Index) scalaPatternType(s *symbol, pat scalaPattern, depth int) string {
	if depth > maxDepth {
		return ""
	}
	if s.typ != "" {
		return idx.scalaReceiverType(s, depth)
	}
	if pat.callback {
		targets := idx.resolve(s.file, s.init, depth+1)
		if len(targets) != 1 || len(targets[0].params) != 1 {
			return ""
		}
		typ, _, ok := strings.Cut(targets[0].params[0], "=>")
		if !ok || strings.TrimSpace(typ) == "" {
			return ""
		}
		return idx.scalaTypeIn(targets[0], strings.TrimSpace(typ), depth+1)
	}
	if pat.constructor == "" {
		return idx.receiver(s.file, s.init, depth+1)
	}
	path := idx.scalaTypeIn(s, pat.constructor, depth+1)
	if path == "" {
		// scala.Some is the standard single-element extractor for Option.
		// Local declarations, user imports and other containers take priority.
		if pat.constructor == "Some" && pat.count == 1 && s.file.imports["Some"] == "" {
			values := idx.resolve(s.file, s.init, depth+1)
			if len(values) == 1 {
				v := values[0]
				if v.typ == "scala.Option" || v.typ == "Option" && idx.scalaReceiverType(v, depth+1) == "" {
					return idx.scalaTypeIn(v, v.typeArgument(0), depth+1)
				}
			}
		}
		return ""
	}
	var ctor *symbol
	for _, candidate := range idx.lookup(s.file, path, -1) {
		if candidate.file.scala && candidate.kind == class && !candidate.static && len(candidate.params) == pat.count {
			if ctor != nil {
				return ""
			}
			ctor = candidate
		}
	}
	if ctor == nil || pat.index < 0 || pat.index >= len(ctor.params) {
		return ""
	}
	fieldType := ctor.params[pat.index]
	formals := strings.TrimSuffix(ctor.typeArgs, ">")
	i := 0
	for name := range strings.SplitSeq(formals, ",") {
		if name != fieldType || name == "" {
			i++
			continue
		}
		// Resolve the actual argument in the scrutinee's declaring file,
		// where its imports are visible, not in the extractor's package.
		values := idx.resolve(s.file, s.init, depth+1)
		if len(values) != 1 {
			return ""
		}
		value := values[0]
		if idx.typePath(value.file, value.typ, false) != path {
			return ""
		}
		return idx.typePath(value.file, value.typeArgument(i), false)
	}
	return idx.scalaTypeIn(ctor, fieldType, depth+1)
}
