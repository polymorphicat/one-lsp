package lexical

import "strings"

// Resolve a short chain of object-like integer aliases at the point of
// use. A feature test can also forward one identifier or form a lookup key
// with a literal prefix, e.g. HAS(x) -> FEATURE_##x. Only explicit facts
// can establish support. Neither a compiler name nor the host is evidence.
func (p *nativeConditions) macroInteger(name, arg string) (uint64, bool) {
	for range 16 {
		m, ok := p.macro(name)
		if !ok || !m.defined {
			return 0, ok && arg == ""
		}
		body := strings.TrimSpace(m.value)
		for range 8 {
			if len(body) < 2 || body[0] != '(' || body[len(body)-1] != ')' {
				break
			}
			body = strings.TrimSpace(body[1 : len(body)-1])
		}
		if arg == "" {
			if m.parameter != "" {
				break
			}
			if !macroIdentifier(body) {
				return ppInteger(body)
			}
			name = body
			continue
		}
		switch m.parameter {
		case "*":
			return 0, false
		case "":
			if !macroIdentifier(body) {
				return 0, false
			}
			name = body
			continue
		}
		if v, ok := ppInteger(body); ok {
			return v, true
		}
		if prefix, suffix, ok := strings.Cut(body, "##"); ok {
			prefix = strings.TrimSpace(prefix)
			if !macroIdentifier(prefix) || prefix == m.parameter || strings.TrimSpace(suffix) != m.parameter || len(prefix)+len(arg) > 256 {
				break
			}
			name, arg = prefix+arg, ""
			continue
		}
		// A forwarded argument may itself expand before token pasting.
		// Do not substitute a different value or expand an expression.
		fn, params, ok := strings.Cut(body, "(")
		id, end := strings.CutSuffix(params, ")")
		fn = strings.TrimSpace(fn)
		if !ok || !end || !macroIdentifier(fn) || fn == m.parameter || strings.TrimSpace(id) != m.parameter {
			break
		}
		if a, known := p.macro(arg); a.unknown || known && a.defined && a.parameter == "" {
			break
		}
		name = fn
	}
	return 0, false
}
