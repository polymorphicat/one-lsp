package jar

import (
	"encoding/binary"
	"fmt"
	"maps"
	"strings"
)

// KotlinInfo describes the Kotlin source view of JVM public declarations.
// Signatures for the Java view remain available independently.
type KotlinInfo struct {
	Package, Declaration string
	Facade, Singleton    bool
	Members              []KotlinMember
	Parameters           []string
}
type KotlinMember struct {
	Name, Signature, Receiver, Type           string
	JVMName, Descriptor                       string
	SetterName, SetterDescriptor              string
	Params                                    []string
	MinArgs                                   int
	Vararg, Property, Mutable, Alias, Suspend bool
}

type resolver struct {
	names    []string
	types    []value
	nullable int
	params   map[int]string
	budget   *int
}

func (r resolver) name(i int) string {
	if i < 0 || i >= len(r.names) || *r.budget <= 0 {
		return ""
	}
	name := r.names[i]
	*r.budget -= len(name)
	if strings.ContainsAny(name, "\r\n\x00") {
		return ""
	}
	return name
}
func (r resolver) table(m message) resolver {
	if t := m.blob(30).parse(); t != nil {
		r.types = t[1]
		r.nullable = t.number(2, -1)
	}
	return r
}
func (r resolver) typeAt(i, depth int) string {
	if i < 0 || i >= len(r.types) {
		return ""
	}
	v := r.render(r.types[i].data, depth)
	if r.nullable >= 0 && i >= r.nullable && !strings.HasSuffix(v, "?") {
		v += "?"
	}
	return v
}
func (r resolver) typ(m message, inline, id, depth int) string {
	if w := m.blob(inline); w != nil {
		return r.render(w, depth)
	}
	return r.typeAt(m.number(id, -1), depth)
}
func (r resolver) render(w wire, depth int) string {
	if depth > 32 || *r.budget <= 0 {
		return ""
	}
	*r.budget -= len(w) + 1
	m := w.parse()
	var name string
	switch {
	case m[6] != nil:
		name = qualified(r.name(m.number(6, -1)))
	case m[12] != nil:
		name = qualified(r.name(m.number(12, -1)))
	case m[7] != nil:
		name = r.params[m.number(7, -1)]
	case m[9] != nil:
		name = r.name(m.number(9, -1))
	}
	if name == "" {
		return ""
	}
	if outer := r.typ(m, 10, 11, depth+1); outer != "" {
		name = outer + "." + name[strings.LastIndexByte(name, '.')+1:]
	}
	var args []string
	for _, v := range m[2] {
		if *r.budget <= 0 {
			return ""
		}
		a := v.data.parse()
		t := r.typ(a, 2, 3, depth+1)
		switch a.number(1, 2) {
		case 0:
			t = "in " + t
		case 1:
			t = "out " + t
		case 3:
			t = "*"
		}
		args = append(args, t)
	}
	if len(args) > 0 {
		if strings.HasPrefix(name, "kotlin.Function") {
			prefix := ""
			for _, annotation := range m[100] {
				if len(args) > 1 && r.name(annotation.data.parse().number(1, -1)) == "kotlin/ExtensionFunctionType" {
					prefix = args[0] + "."
					args = args[1:]
					break
				}
			}
			name = prefix + "(" + strings.Join(args[:len(args)-1], ", ") + ") -> " + args[len(args)-1]
			if m.number(3, 0) != 0 {
				name = "(" + name + ")"
			}
		} else {
			name += "<" + strings.Join(args, ", ") + ">"
		}
	}
	if m.number(3, 0) != 0 {
		name += "?"
	}
	return name
}
func (r resolver) formals(fields []value) (resolver, string, string) {
	if len(fields) == 0 {
		return r, "", ""
	}
	r.params = maps.Clone(r.params)
	for _, f := range fields {
		m := f.data.parse()
		r.params[m.number(1, 0)] = r.name(m.number(2, -1))
	}
	var args, extra []string
	for _, f := range fields {
		m := f.data.parse()
		name := r.params[m.number(1, 0)]
		arg := name
		switch m.number(4, 2) {
		case 0:
			arg = "in " + arg
		case 1:
			arg = "out " + arg
		}
		if m.number(3, 0) != 0 {
			arg = "reified " + arg
		}
		var bounds []string
		for _, t := range m[5] {
			bounds = append(bounds, r.render(t.data, 0))
		}
		for _, i := range m.ints(6) {
			bounds = append(bounds, r.typeAt(i, 0))
		}
		for i, t := range bounds {
			if t == "kotlin.Any?" {
				continue
			}
			if i == 0 {
				arg += " : " + t
			} else {
				extra = append(extra, name+" : "+t)
			}
		}
		args = append(args, arg)
	}
	where := ""
	if len(extra) > 0 {
		where = " where " + strings.Join(extra, ", ")
	}
	return r, "<" + strings.Join(args, ", ") + ">", where
}

func visibility(flags int) string {
	switch (flags >> 1) & 7 {
	case 2:
		return "protected "
	case 3:
		return "public "
	}
	return ""
}
func (r resolver) arguments(values []value, k *KotlinMember) string {
	k.Params = []string{}
	var args []string
	for _, v := range values {
		a := v.data.parse()
		param := r.name(a.number(2, -1))
		t := r.typ(a, 3, 5, 0)
		def := a.number(1, 0)&2 != 0
		if elt := r.typ(a, 4, 6, 0); elt != "" {
			param = "vararg " + param
			t = elt
			k.Vararg = true
		} else if !def {
			k.MinArgs++
		}
		param += ": " + t
		if def {
			param += " = …"
		}
		args = append(args, param)
		k.Params = append(k.Params, t)
	}
	return "(" + strings.Join(args, ", ") + ")"
}

func (r resolver) callable(m message, property bool) KotlinMember {
	flag, id := 9, 8
	if property {
		flag, id = 11, 10
	}
	flags := m.number(flag, m.number(1, 6))
	prefix := visibility(flags)
	if prefix == "" {
		return KotlinMember{}
	}
	r, formal, where := r.table(m).formals(m[4])
	k := KotlinMember{Name: r.name(m.number(2, -1)), Receiver: r.typ(m, 5, id, 0), Property: property, Type: r.typ(m, 3, id-1, 0)}
	if k.Type == "" || k.Name == "" {
		return KotlinMember{}
	}
	label := k.Name
	if k.Receiver != "" {
		label = k.Receiver + "." + label
	}
	sig := m.blob(100).parse()
	if property {
		k.Mutable = flags&(1<<8) != 0
		if k.Mutable {
			prefix += "var "
		} else {
			prefix += "val "
		}
		if setter := sig.blob(4).parse(); setter != nil {
			k.SetterName = r.name(setter.number(1, -1))
			k.SetterDescriptor = r.name(setter.number(2, -1))
		}
		if sig[3] != nil {
			sig = sig.blob(3).parse()
		} else {
			sig = sig.blob(1).parse()
		}
	} else {
		if flags&(1<<10) != 0 {
			prefix += "inline "
		}
		k.Suspend = flags&(1<<13) != 0
		if k.Suspend {
			prefix += "suspend "
		}
		prefix += "fun "
		label += r.arguments(m[6], &k)
	}
	if formal != "" {
		prefix += formal + " "
	}
	k.JVMName = r.name(sig.number(1, -1))
	if k.JVMName == "" {
		k.JVMName = k.Name
	}
	k.Descriptor = r.name(sig.number(2, -1))
	k.Signature = prefix + label + ": " + k.Type + where
	return k
}

func (a kotlinAnnotation) decode(c Class) *KotlinInfo {
	if len(a.d1) == 0 || a.major > 2 || a.kind != 1 && a.kind != 2 && a.kind != 5 {
		return nil
	}
	raw := a.bytes()
	length, n := binary.Uvarint(raw)
	if n <= 0 || length > uint64(len(raw)-n) {
		return nil
	}
	names := stringTable(raw[n:n+int(length)], a.d2)
	m := wire(raw[n+int(length):]).parse()
	if names == nil || m == nil {
		return nil
	}
	budget := 4 << 20
	r := resolver{names: names, params: map[int]string{}, nullable: -1, budget: &budget}.table(m)
	pkg, name := splitName(c.Name)
	if a.pkg != "" {
		pkg = a.pkg
	}
	info := &KotlinInfo{Package: pkg, Facade: a.kind != 1}
	field := 3
	if !info.Facade {
		field = 9
		var formal, where string
		r, formal, where = r.formals(m[5])
		for _, param := range m[5] {
			info.Parameters = append(info.Parameters, r.params[param.data.parse().number(1, 0)])
		}
		flags := m.number(1, 6)
		kind := (flags >> 6) & 7
		keyword := []string{"class", "interface", "enum class", "enum entry", "annotation class", "object", "companion object", "class"}[kind]
		info.Singleton = kind == 5 || kind == 6
		if flags&(1<<10) != 0 {
			keyword = "data " + keyword
		}
		if flags&(1<<13) != 0 {
			keyword = "value " + keyword
		}
		info.Declaration = visibility(flags) + keyword + " " + name + formal
		for _, v := range m[8] {
			ctor := v.data.parse()
			flags := ctor.number(1, 6)
			// The primary constructor is not marked IS_SECONDARY.
			if flags&(1<<4) == 0 && visibility(flags) != "" {
				if visibility(flags) == "protected " {
					info.Declaration += " protected constructor"
				}
				info.Declaration += r.arguments(ctor[2], &KotlinMember{})
				break
			}
		}
		var bases []string
		for _, v := range m[6] {
			if t := r.render(v.data, 0); t != "" && t != "kotlin.Any" {
				bases = append(bases, t)
			}
		}
		for _, i := range m.ints(2) {
			if t := r.typeAt(i, 0); t != "" && t != "kotlin.Any" {
				bases = append(bases, t)
			}
		}
		if len(bases) > 0 {
			info.Declaration += " : " + strings.Join(bases, ", ")
		}
		info.Declaration += where
	}
	for i := 0; i < 3; i++ {
		for _, v := range m[field+i] {
			if budget <= 0 || len(info.Members) >= 8192 {
				return nil
			}
			md := v.data.parse()
			var k KotlinMember
			if i < 2 {
				k = r.callable(md, i == 1)
			} else {
				if visibility(md.number(1, 6)) == "" {
					continue
				}
				tr, p, _ := r.formals(md[3])
				k.Name = r.name(md.number(2, -1))
				k.Type = tr.typ(md, 4, 5, 0)
				k.Alias = true
				k.Signature = fmt.Sprintf("typealias %s%s = %s", k.Name, p, k.Type)
			}
			if k.Name != "" {
				budget -= len(k.Signature)
				if budget < 0 {
					return nil
				}
				info.Members = append(info.Members, k)
			}
		}
	}
	return info
}
func splitName(name string) (string, string) {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i], name[i+1:]
	}
	return "", name
}
