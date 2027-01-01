package lexical

import (
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func ppBool(truth bool) ppTruth {
	if truth {
		return ppYes
	}
	return ppNo
}

// Accept only non-negative integer operands. Reject arithmetic, mixed sign
// conversions and token sequences that would need macro expansion.
func ppInteger(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	digits := strings.TrimRight(s, "uUlL")
	switch s[len(digits):] {
	case "", "u", "U", "l", "L", "ll", "LL", "ul", "uL", "Ul", "UL", "lu", "lU", "Lu", "LU",
		"ull", "uLL", "Ull", "ULL", "llu", "llU", "LLu", "LLU":
	default:
		return 0, false
	}
	// ParseUint with base zero also accepts Go's 0o and _ extensions.
	if strings.ContainsAny(digits, "_oO") {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 0, 64)
	return n, err == nil
}

func (p *nativeConditions) integer(n *ts.Node, depth int) (uint64, bool) {
	if n == nil || depth > 32 || n.HasError() {
		return 0, false
	}
	switch n.Kind() {
	case "parenthesized_expression":
		if n.NamedChildCount() == 1 {
			return p.integer(n.NamedChild(0), depth+1)
		}
	case "number_literal":
		return ppInteger(n.Utf8Text(p.src))
	case "identifier":
		return p.macroInteger(n.Utf8Text(p.src), "")
	case "call_expression":
		fn, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
		if fn != nil && fn.Kind() == "identifier" && args != nil && args.ChildCount() == 3 && args.Child(1).Kind() == "identifier" {
			return p.macroInteger(fn.Utf8Text(p.src), args.Child(1).Utf8Text(p.src))
		}
	}
	return 0, false
}

func (p *nativeConditions) compare(n *ts.Node, op string, depth int) ppTruth {
	left, ok := p.integer(n.ChildByFieldName("left"), depth+1)
	if !ok {
		return ppUnknown
	}
	right, ok := p.integer(n.ChildByFieldName("right"), depth+1)
	if !ok {
		return ppUnknown
	}
	switch op {
	case "==":
		return ppBool(left == right)
	case "!=":
		return ppBool(left != right)
	case ">=":
		return ppBool(left >= right)
	case "<=":
		return ppBool(left <= right)
	case "<":
		return ppBool(left < right)
	case ">":
		return ppBool(left > right)
	}
	return ppUnknown
}
