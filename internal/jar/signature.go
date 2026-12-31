package jar

import "strings"

// JVMS 4.7.9.1. Keep descriptors for binary linkage and resolution. A
// malformed optional Signature never replaces a valid erased descriptor.
type sigParser struct {
	rest    string
	invalid bool
}

func (p *sigParser) eat(ch byte) bool {
	if p.rest == "" || p.rest[0] != ch {
		return false
	}
	p.rest = p.rest[1:]
	return true
}
func (p *sigParser) word() string {
	i := strings.IndexAny(p.rest, ":;<>.()[]^")
	if i <= 0 {
		p.invalid = true
		return ""
	}
	w := p.rest[:i]
	p.rest = p.rest[i:]
	return qualified(w)
}
func (p *sigParser) typ(depth int) string {
	if p.invalid || depth > 48 || p.rest == "" {
		p.invalid = true
		return ""
	}
	ch := p.rest[0]
	p.rest = p.rest[1:]
	switch ch {
	case '[':
		return p.typ(depth+1) + "[]"
	case 'T':
		name := p.word()
		if !p.eat(';') {
			p.invalid = true
		}
		return name
	case 'L':
		var out strings.Builder
		for !p.invalid {
			out.WriteString(p.word())
			if p.eat('<') {
				out.WriteString("<")
				first := true
				for !p.invalid && !p.eat('>') {
					if !first {
						out.WriteString(", ")
					}
					first = false
					if p.eat('*') {
						out.WriteString("?")
						continue
					}
					if p.eat('+') {
						out.WriteString("? extends ")
					} else if p.eat('-') {
						out.WriteString("? super ")
					}
					out.WriteString(p.typ(depth + 1))
				}
				out.WriteString(">")
			}
			if p.eat(';') {
				return out.String()
			}
			if !p.eat('.') {
				p.invalid = true
			}
			out.WriteByte('.')
		}
	default:
		if t := primitives[ch]; t != "" && ch != 'V' {
			return t
		}
	}
	p.invalid = true
	return ""
}
func (p *sigParser) formals() (string, []string) {
	if !p.eat('<') {
		return "", nil
	}
	var declarations, names []string
	for !p.invalid && !p.eat('>') {
		v := p.word()
		names = append(names, v)
		if !p.eat(':') {
			p.invalid = true
			break
		}
		var bounds []string
		if !strings.HasPrefix(p.rest, ":") {
			if first := p.typ(0); first != "java.lang.Object" {
				bounds = append(bounds, first)
			}
		}
		for p.eat(':') {
			bounds = append(bounds, p.typ(0))
		}
		if len(bounds) > 0 {
			v += " extends " + strings.Join(bounds, " & ")
		}
		declarations = append(declarations, v)
	}
	return "<" + strings.Join(declarations, ", ") + ">", names
}

func (c *Class) classSignature(sig string) {
	if sig == "" {
		return
	}
	p := sigParser{rest: sig}
	declaration, names := p.formals()
	base := p.typ(0)
	var interfaces []string
	for p.rest != "" && !p.invalid {
		interfaces = append(interfaces, p.typ(0))
	}
	if p.invalid {
		return
	}
	if base != "java.lang.Object" && !c.Interface && !c.Enum {
		declaration += " extends " + base
	}
	if len(interfaces) > 0 && !c.Annotation {
		if c.Interface {
			declaration += " extends "
		} else {
			declaration += " implements "
		}
		declaration += strings.Join(interfaces, ", ")
	}
	c.GenericSuffix = declaration
	c.Parameters = names
	c.GenericBases = append([]string{base}, interfaces...)
}
func (m *Member) memberSignature(sig string) {
	if sig == "" {
		return
	}
	p := sigParser{rest: sig}
	if m.Params == nil {
		t := p.typ(0)
		if !p.invalid && p.rest == "" {
			m.GenericType = t
		}
		return
	}
	decl, _ := p.formals()
	if !p.eat('(') {
		return
	}
	var args []string
	for !p.invalid && !p.eat(')') {
		args = append(args, p.typ(0))
	}
	ret := "void"
	if !p.eat('V') {
		ret = p.typ(0)
	}
	var exceptions []string
	for p.eat('^') {
		exceptions = append(exceptions, p.typ(0))
	}
	if p.invalid || p.rest != "" || len(args) != len(m.Params) {
		return
	}
	m.FormalParameters, m.GenericType, m.GenericParams = decl, ret, args
	if len(exceptions) > 0 {
		m.Throws = exceptions
	}
}
