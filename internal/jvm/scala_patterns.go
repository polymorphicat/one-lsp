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
	var scrutinee *reference
	if block := n.Parent(); block != nil {
		if match := block.Parent(); match != nil && b.kind(match) == "match_expression" {
			scrutinee = b.expression(b.field(match, "value"))
		}
	}
	bind := func(id *node, shape scalaPattern) {
		var typ *node
		if b.kind(id) == "typed_pattern" {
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
			s.init = scrutinee
		}
		if b.patterns == nil {
			b.patterns = make(map[*symbol]scalaPattern)
		}
		b.patterns[s] = shape
	}
	if b.kind(pattern) != "case_class_pattern" {
		bind(pattern, scalaPattern{})
		return
	}
	name := b.scalaType(b.field(pattern, "type"))
	if name == "" {
		return
	}
	var args []*node
	for i := uint(0); i < pattern.ChildCount(); i++ {
		if arg := pattern.Child(i); arg.IsNamed() && !arg.IsExtra() && pattern.FieldNameForChild(uint32(i)) == "pattern" {
			args = append(args, arg)
		}
	}
	for i, id := range args {
		bind(id, scalaPattern{name, i, len(args)})
	}
}

func (idx *Index) scalaPatternType(s *symbol, pat scalaPattern, depth int) string {
	if depth > maxDepth {
		return ""
	}
	if s.typ != "" {
		return idx.scalaReceiverType(s, depth)
	}
	if pat.constructor == "" {
		return idx.receiver(s.file, s.init, depth+1)
	}
	paths := idx.paths(s.file, pat.constructor)
	if len(paths) != 1 {
		return ""
	}
	var ctor *symbol
	for _, candidate := range idx.lookup(s.file, paths[0], -1) {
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
		if idx.typePath(value.file, value.typ, false) != paths[0] {
			return ""
		}
		return idx.typePath(value.file, value.typeArgument(i), false)
	}
	return idx.typePath(ctor.file, fieldType, false)
}
