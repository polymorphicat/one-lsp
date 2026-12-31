// Package jar reads the public JVM API of a class without executing bytecode.
package jar

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Only constant pool names, descriptors and hierarchy are needed. In
// particular Code attributes and annotation bodies are never retained.
type decoder struct {
	data       []byte
	err        error
	utf        []string
	classes    []uint16
	integers   map[uint16]int
	sourceFile string
	remaining  int // bound expansion of repeated constant pool references
}

var errInvalid = errors.New("invalid Java class")

func (d *decoder) take(n int) []byte {
	if d.err != nil || n < 0 || n > len(d.data) {
		d.err = errInvalid
		return nil
	}
	b := d.data[:n]
	d.data = d.data[n:]
	return b
}
func (d *decoder) u1() byte {
	if b := d.take(1); b != nil {
		return b[0]
	}
	return 0
}
func (d *decoder) u2() uint16 {
	if b := d.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}
func (d *decoder) u4() uint32 {
	if b := d.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (d *decoder) pool() {
	n := int(d.u2())
	if n < 1 || n > len(d.data) {
		d.err = errInvalid
		return
	}
	d.utf = make([]string, n)
	d.classes = make([]uint16, n)
	for i := 1; i < n && d.err == nil; i++ {
		switch d.u1() {
		case 1:
			d.utf[i] = string(d.take(int(d.u2())))
		case 7:
			d.classes[i] = d.u2()
		case 3:
			if d.integers == nil {
				d.integers = make(map[uint16]int)
			}
			d.integers[uint16(i)] = int(d.u4())
		case 4, 9, 10, 11, 12, 17, 18:
			d.take(4)
		case 5, 6:
			d.take(8)
			i++
		case 8, 16, 19, 20:
			d.take(2)
		case 15:
			d.take(3)
		default:
			d.err = errInvalid
		}
	}
}

func (d *decoder) text(i uint16) string {
	if int(i) >= len(d.utf) || d.utf[i] == "" {
		d.err = errInvalid
		return ""
	}
	d.remaining -= len(d.utf[i])
	if d.remaining < 0 || strings.ContainsAny(d.utf[i], "\r\n") {
		d.err = errInvalid
		return ""
	}
	return d.utf[i]
}
func (d *decoder) class() string {
	i := d.u2()
	if int(i) >= len(d.classes) {
		d.err = errInvalid
		return ""
	}
	if i == 0 {
		return ""
	}
	return qualified(d.text(d.classes[i]))
}

func qualified(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "/", "."), "$", ".")
}

// Attr readers operate on a bounded slice. Code, stack maps and debugging
// tables are never expanded. Optional metadata is isolated from the main reader.
func (d *decoder) attributes(m *Member, meta *kotlinAnnotation) string {
	var signature string
	for i := int(d.u2()); i > 0 && d.err == nil; i-- {
		name := d.text(d.u2())
		data := d.take(int(d.u4()))
		a := *d
		a.data = data
		switch name {
		case "SourceFile":
			if m == nil && len(data) == 2 {
				d.sourceFile = a.text(a.u2())
			}
		case "Signature":
			if len(data) == 2 {
				signature = a.text(a.u2())
			}
		case "MethodParameters":
			if m != nil {
				for n := int(a.u1()); n > 0 && a.err == nil; n-- {
					key := a.u2()
					a.u2()
					v := ""
					if key != 0 {
						v = a.text(key)
					}
					m.ParamNames = append(m.ParamNames, v)
				}
			}
		case "Exceptions":
			if m != nil {
				for n := int(a.u2()); n > 0 && a.err == nil; n-- {
					m.Throws = append(m.Throws, a.class())
				}
			}
		case "RuntimeVisibleAnnotations":
			if meta != nil {
				a.annotations(meta)
			}
		}
		d.remaining = a.remaining
	}
	return signature
}

type Class struct {
	SourceFile                  string
	GenericSuffix               string
	Parameters, GenericBases    []string
	Kotlin                      *KotlinInfo
	Name                        string
	Interface, Annotation, Enum bool
	Bases                       []string
	Members                     []Member
	Constructors                []Member
}
type Member struct {
	Descriptor, FormalParameters, GenericType string
	GenericParams, ParamNames, Throws         []string
	Name, Type                                string
	Params                                    []string // nil for fields, empty slice for a method with no arguments
	Static, Protected, Varargs                bool
}

func Decode(data []byte) (Class, error) {
	d := decoder{data: data, remaining: 4 << 20}
	if d.u4() != 0xcafebabe {
		return Class{}, errInvalid
	}
	d.take(4)
	d.pool()
	flags := d.u2()
	c := Class{Name: d.class(), Interface: flags&0x0200 != 0, Annotation: flags&0x2000 != 0, Enum: flags&0x4000 != 0}
	if super := d.class(); super != "" && super != "java.lang.Object" {
		c.Bases = append(c.Bases, super)
	}
	for n := int(d.u2()); n > 0 && d.err == nil; n-- {
		c.Bases = append(c.Bases, d.class())
	}
	for _, method := range []bool{false, true} {
		for n := int(d.u2()); n > 0 && d.err == nil; n-- {
			access := d.u2()
			name := d.text(d.u2())
			desc := d.text(d.u2())
			m := Member{Descriptor: desc, Name: name, Static: access&8 != 0, Protected: access&4 != 0, Varargs: method && access&0x80 != 0}
			sig := d.attributes(&m, nil)
			// public/protected, non-synthetic; omit bridge methods and static initializers.
			if access&0x5 == 0 || access&0x1000 != 0 || (strings.HasPrefix(name, "<") && name != "<init>") || method && access&0x40 != 0 {
				continue
			}

			if method {
				if !strings.HasPrefix(desc, "(") {
					return Class{}, errInvalid
				}
				desc = desc[1:]
				m.Params = []string{}
				for !strings.HasPrefix(desc, ")") {
					typ := descriptor(&desc)
					if typ == "" || typ == "void" || len(m.Params) >= 255 {
						return Class{}, errInvalid
					}
					m.Params = append(m.Params, typ)
				}
				desc = desc[1:]
			}
			m.Type = descriptor(&desc)
			if m.Type == "" || desc != "" || !method && m.Type == "void" {
				return Class{}, errInvalid
			}
			if len(c.Members)+len(c.Constructors) >= 8192 {
				return Class{}, errInvalid
			}
			m.memberSignature(sig)
			if name == "<init>" {
				_, m.Name = splitName(c.Name)
				m.Type, m.GenericType = "", ""
				c.Constructors = append(c.Constructors, m)
			} else {
				c.Members = append(c.Members, m)
			}
		}
	}
	var annotation kotlinAnnotation
	c.classSignature(d.attributes(nil, &annotation))
	c.SourceFile = d.sourceFile
	c.Kotlin = annotation.decode(c)
	if d.err != nil || c.Name == "" || len(d.data) != 0 {
		return Class{}, errInvalid
	}
	return c, nil
}

var primitives = map[byte]string{'Z': "boolean", 'B': "byte", 'C': "char", 'S': "short", 'I': "int", 'J': "long", 'F': "float", 'D': "double", 'V': "void"}

func descriptor(desc *string) string {
	s := strings.TrimLeft(*desc, "[")
	depth := len(*desc) - len(s)
	if s == "" || depth > 255 {
		return ""
	}
	typ := primitives[s[0]]
	if s[0] == 'L' {
		end := strings.IndexByte(s, ';')
		if end <= 1 {
			return ""
		}
		typ = qualified(s[1:end])
		s = s[end:]
	}
	if typ == "" || typ == "void" && depth != 0 {
		return ""
	}
	*desc = s[1:]
	return typ + strings.Repeat("[]", depth)
}

// Signature returns a single Java-style declaration, not a decompilation.
func (m Member) Signature() string {
	access := "public "
	if m.Protected {
		access = "protected "
	}
	if m.Static {
		access += "static "
	}
	if m.FormalParameters != "" {
		access += m.FormalParameters + " "
	}
	typ := m.Type
	if m.GenericType != "" {
		typ = m.GenericType
	}
	if typ != "" {
		access += typ + " "
	}
	signature := access + m.Name
	if m.Params != nil {
		params := make([]string, len(m.Params))
		for i, t := range m.Params {
			if len(m.GenericParams) == len(m.Params) {
				t = m.GenericParams[i]
			}
			if m.Varargs && i == len(m.Params)-1 {
				t = strings.TrimSuffix(t, "[]") + "..."
			}
			label := fmt.Sprintf("arg%d", i)
			if len(m.ParamNames) == len(m.Params) && m.ParamNames[i] != "" {
				label = m.ParamNames[i]
			}
			params[i] = t + " " + label
		}
		signature += "(" + strings.Join(params, ", ") + ")"
	}
	if len(m.Throws) > 0 {
		signature += " throws " + strings.Join(m.Throws, ", ")
	}
	return signature
}
