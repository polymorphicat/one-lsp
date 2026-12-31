package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Calls of the same spelling in a single file can select different overloads.
// Store source-local facts only, including calls with no literal arguments.
type csSite struct {
	scope                string
	receiver             protocol.Position
	first, argc, generic int
	member, call, static bool
}

func (b *builder) csSite(at protocol.Position, prefix string) csSite {
	if b.cs.sites == nil {
		b.cs.sites = make(map[protocol.Position]csSite)
	}
	site := b.cs.sites[at]
	site.scope = strings.TrimSuffix(prefix, ".")
	return site
}

func csPassMode(token string) byte {
	switch token {
	case "out", "ref", "in":
		return token[0]
	}
	return 0
}

// A declared primitive local rules out incompatible overloads. These
// markers are never reported to the user as literal diagnostics.
func (b *builder) csArgumentKind(arg, value *ts.Node, s *scope) string {
	if value == nil {
		for i := uint(0); i < arg.ChildCount(); i++ {
			if mode := csPassMode(arg.Child(i).Kind()); mode != 0 {
				return "\x00" + string(mode)
			}
		}
		return ""
	}
	if value.Kind() == "identifier" {
		if ref, ok := s.lookup(b.text(value)); ok && ref.module == "" {
			switch t := b.cs.locals[ref.span]; t {
			case "string", "bool":
				return "\x00" + t
			case "byte", "sbyte", "short", "ushort", "int", "uint", "long", "ulong":
				return "\x00integer"
			}
		}
	}
	return ""
}

func (b *builder) csArguments(n *ts.Node, s *scope, prefix string) {
	fn, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if fn == nil || args == nil {
		return
	}
	switch fn.Kind() {
	case "member_access_expression":
		fn = fn.ChildByFieldName("name")
	case "conditional_access_expression":
		if fn.NamedChildCount() < 2 {
			return
		}
		fn = fn.NamedChild(1).ChildByFieldName("name")
	}
	generic := 0
	if fn != nil && fn.Kind() == "generic_name" && fn.NamedChildCount() == 2 {
		generic = int(fn.NamedChild(1).NamedChildCount())
		fn = fn.NamedChild(0)
	}
	if fn == nil || fn.Kind() != "identifier" {
		return
	}
	at := b.span(fn).Start
	site := b.csSite(at, prefix)
	site.call, site.generic = true, generic
	_, site.static = s.lookup(csStaticContext)
	site.first = len(b.cs.literals)
	if n.HasError() || args.NamedChildCount() > maxCallArgs {
		site.argc = -1
	} else {
		for i := uint(0); i < args.NamedChildCount(); i++ {
			arg := args.NamedChild(i)
			if arg.IsExtra() {
				continue
			}
			site.argc++
			if label := arg.ChildByFieldName("name"); label != nil {
				b.reference(label, binding{module: qualified, name: csLabel + "." + strings.TrimPrefix(b.text(label), "@"), span: b.span(fn)})
			}
		}
		b.cs.literals = b.collectArguments(fn, args, b.cs.literals, s)
	}
	b.cs.sites[at] = site
}

func (c *csFile) callArguments(at protocol.Position, site csSite) literalArguments {
	if !site.call || site.first < 0 || site.first >= len(c.literals) {
		return nil
	}
	end := site.first
	for end < len(c.literals) && c.literals[end].method.Start == at {
		end++
	}
	return c.literals[site.first:end]
}

// No ranking by resemblance. Select an overload only if arity, labels and
// incompatible primitive literals rule out all other candidates.
func (s csSite) matches(m *csMethod, args literalArguments, extension bool) (bool, bool) {
	if !s.call {
		return true, true
	}
	if s.generic > 0 && s.generic != m.generic || s.generic == 0 && m.requiresTypeArgs {
		return false, false
	}
	sig := m.callSignature
	modes := m.modes
	if extension {
		if modes != "" {
			modes = modes[1:]
		}
		if len(sig.parameters) == 0 || len(sig.names) == 0 {
			return false, false
		}
		sig.parameters = sig.parameters[1:]
		sig.names = sig.names[1:]
		sig.required = max(0, sig.required-1)
	}
	if s.argc < sig.required || s.argc > len(sig.parameters) {
		return false, false
	}
	byRef := strings.Count(modes, "r") + strings.Count(modes, "o")
	if len(args) == 0 {
		return byRef == 0, byRef == 0
	}
	slots, ok := sig.bind(args)
	if !ok {
		return false, false
	}
	for i, arg := range args {
		kind, marker := strings.CutPrefix(arg.kind, "\x00")
		if marker && len(kind) == 1 {
			if int(slots[i]) >= len(modes) || modes[slots[i]] != kind[0] {
				return false, false
			}
			if kind != "i" {
				byRef--
			}
			continue
		}
		if kind != "" && csLiteralMismatch(sig.parameters[slots[i]], kind) {
			return !marker, false
		}
	}
	return byRef == 0, byRef == 0
}
