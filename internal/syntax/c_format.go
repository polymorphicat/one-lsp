package syntax

import (
	"bytes"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Macro arguments can be stringified, making their whitespace significant.
// Keep invocations of local function-like macros opaque, including definitions
// inside conditional directives which the formatter never visits.
func cFunctionMacros(src []byte) map[string]bool {
	names := map[string]bool{}
	for line := range bytes.Lines(src) {
		rest, ok := bytes.CutPrefix(bytes.TrimLeft(line, " \t"), []byte("#"))
		if !ok {
			continue
		}
		parts := bytes.Fields(rest)
		if len(parts) < 2 || string(parts[0]) != "define" {
			continue
		}
		if i := bytes.IndexByte(parts[1], '('); i > 0 {
			names[string(parts[1][:i])] = true
		}
	}
	return names
}

func cMacroCall(n *ts.Node, kind string, src []byte, names map[string]bool) bool {
	if len(names) == 0 || kind != "call_expression" {
		return false
	}
	fn := n.ChildByFieldName("function")
	return fn != nil && fn.Kind() == "identifier" && names[fn.Utf8Text(src)]
}
