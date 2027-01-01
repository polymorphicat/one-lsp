package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Zero means there isn't enough information to reject any literal. Keep
// the original spelling for hover and diagnostics, and resolve aliases in
// the declaring module before a caller in another module checks the mask.
type pyKinds uint8

const (
	pyBool pyKinds = 1 << iota
	pyInt
	pyFloat
	pyComplex
	pyBytes
	pyString
	pyNone
)

type pyHint struct {
	annotation string
	kinds      pyKinds
}

type pyConflict struct {
	span            protocol.Range
	annotation, got string
	returned        bool
}

func pyKind(name string) pyKinds {
	switch name {
	case "bool":
		return pyBool
	case "int":
		return pyInt
	case "float":
		return pyFloat
	case "complex":
		return pyComplex
	case "bytes":
		return pyBytes
	case "str":
		return pyString
	case "None":
		return pyNone
	}
	return 0
}

func (k pyKinds) rejects(got string) bool {
	actual := pyKind(got)
	switch actual {
	case pyBool:
		actual |= pyInt | pyFloat | pyComplex
	case pyInt:
		actual |= pyFloat | pyComplex
	case pyFloat:
		actual |= pyComplex
	}
	return k != 0 && actual != 0 && k&actual == 0
}

func (b *builder) pyHint(typ *ts.Node, s *scope) pyHint {
	if typ == nil || typ.EndByte()-typ.StartByte() > 256 || typ.HasError() {
		return pyHint{}
	}
	return pyHint{annotation: b.text(typ), kinds: b.pyKinds(typ, s)}
}

func (b *builder) pyKinds(typ *ts.Node, s *scope) pyKinds {
	if typ == nil {
		return 0
	}
	switch typ.Kind() {
	case "type", "parenthesized_expression":
		if typ.NamedChildCount() == 1 {
			return b.pyKinds(typ.NamedChild(0), s)
		}
	case "identifier", "none":
		name := b.text(typ)
		if _, shadowed := s.lookup(name); !shadowed {
			return pyKind(name)
		}
	case "binary_operator":
		if b.text(typ.ChildByFieldName("operator")) == "|" {
			return b.pyUnion(typ, 0, s)
		}
	case "generic_type":
		if typ.NamedChildCount() == 2 {
			return b.pyContainer(typ.NamedChild(0), typ.NamedChild(1), 0, s)
		}
	case "subscript":
		return b.pyContainer(typ.ChildByFieldName("value"), typ, 1, s)
	}
	return 0
}

func (b *builder) pyTypingName(name *ts.Node, s *scope) string {
	base, attr, qualified := strings.Cut(b.text(name), ".")
	decl, ok := s.lookup(base)
	if !ok || decl.module != "typing" {
		return ""
	}
	if !qualified {
		return decl.name
	}
	if decl.name == "*" {
		return attr
	}
	return ""
}

func (b *builder) pyContainer(name, args *ts.Node, start uint, s *scope) pyKinds {
	switch b.pyTypingName(name, s) {
	case "Optional":
		if args.NamedChildCount() == start+1 {
			if k := b.pyKinds(args.NamedChild(start), s); k != 0 {
				return k | pyNone
			}
		}
	case "Union":
		return b.pyUnion(args, start, s)
	}
	return 0
}

func (b *builder) pyUnion(args *ts.Node, start uint, s *scope) pyKinds {
	var kinds pyKinds
	for i := start; i < args.NamedChildCount(); i++ {
		item := args.NamedChild(i)
		if item.IsExtra() {
			continue
		}
		kind := b.pyKinds(item, s)
		if kind == 0 {
			return 0
		}
		kinds |= kind
	}
	return kinds
}

func (b *builder) pyCheckLiteral(hint pyHint, value *ts.Node, returned bool) {
	if hint.kinds == 0 || value == nil || value.HasError() || len(b.py.conflicts) >= 100 {
		return
	}
	if got := b.pyLiteralKind(value); hint.kinds.rejects(got) {
		b.py.conflicts = append(b.py.conflicts, pyConflict{span: b.span(value), annotation: hint.annotation, got: got, returned: returned})
	}
}

func (b *builder) pyLiteralKind(arg *ts.Node) string {
	switch arg.Kind() {
	case "integer", "float":
		if arg.EndByte() > arg.StartByte() && strings.ContainsRune("jJ", rune(b.src[arg.EndByte()-1])) {
			return "complex"
		}
		if arg.Kind() == "integer" {
			return "int"
		}
		return "float"
	case "true", "false":
		return "bool"
	case "none":
		return "None"
	case "string":
		if arg.NamedChildCount() > 0 && strings.ContainsAny(b.text(arg.NamedChild(0)), "bB") {
			return "bytes"
		}
		return "str"
	}
	return ""
}
