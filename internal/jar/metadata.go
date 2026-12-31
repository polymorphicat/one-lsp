package jar

import (
	"encoding/binary"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Kotlin stores a protobuf and its string table in the runtime-visible
// kotlin.Metadata annotation. Read values directly, never load a class.
type kotlinAnnotation struct {
	kind, major int
	pkg         string
	d1, d2      []string
}

func (d *decoder) annotations(a *kotlinAnnotation) {
	for n := int(d.u2()); n > 0 && d.err == nil; n-- {
		d.annotation(a, 0)
	}
}
func (d *decoder) annotation(a *kotlinAnnotation, depth int) {
	if d.text(d.u2()) != "Lkotlin/Metadata;" {
		a = nil
	}
	for n := int(d.u2()); n > 0 && d.err == nil; n-- {
		field := d.text(d.u2())
		d.annotationValue(a, field, depth+1)
	}
}
func (d *decoder) annotationValue(a *kotlinAnnotation, field string, depth int) {
	if depth > 32 {
		d.err = errInvalid
		return
	}
	switch d.u1() {
	case '[':
		for n := int(d.u2()); n > 0 && d.err == nil; n-- {
			d.annotationValue(a, field, depth+1)
		}
	case '@':
		d.annotation(nil, depth+1)
	case 'e':
		d.take(4)
	case 's':
		idx := int(d.u2())
		if a == nil || idx >= len(d.utf) {
			return
		}
		raw := d.utf[idx]
		d.remaining -= len(raw)
		if d.remaining < 0 {
			d.err = errInvalid
			return
		}
		v := modifiedUTF(raw)
		switch field {
		case "d1":
			a.d1 = append(a.d1, v)
		case "d2":
			a.d2 = append(a.d2, v)
		case "pn":
			a.pkg = v
		}
	case 'I':
		v := d.integers[d.u2()]
		if a != nil {
			if field == "k" {
				a.kind = v
			}
			if field == "mv" && a.major == 0 {
				a.major = v
			}
		}
	case 'B', 'C', 'D', 'F', 'J', 'S', 'Z', 'c':
		d.take(2)
	default:
		d.err = errInvalid
	}
}

// Modified UTF-8 uses a two-byte zero and encodes surrogate pairs separately.
func modifiedUTF(s string) string {
	s = strings.ReplaceAll(s, "\xc0\x80", "\x00")
	if utf8.ValidString(s) {
		return s
	}
	var units []uint16
	for len(s) > 0 {
		if len(s) >= 3 && s[0] == 0xed && s[1]&0xe0 == 0xa0 {
			units = append(units, 0xd000|uint16(s[1]&63)<<6|uint16(s[2]&63))
			s = s[3:]
		} else {
			r, n := utf8.DecodeRuneInString(s)
			units = utf16.AppendRune(units, r)
			s = s[n:]
		}
	}
	return string(utf16.Decode(units))
}

func (a *kotlinAnnotation) bytes() []byte {
	s := strings.Join(a.d1, "")
	direct := strings.HasPrefix(s, "\x00")
	if direct || strings.HasPrefix(s, "\uffff") {
		_, n := utf8.DecodeRuneInString(s)
		s = s[n:]
	}
	data := make([]byte, 0, len(s))
	var bits uint32
	var count uint
	for _, r := range s {
		if direct {
			data = append(data, byte(r))
			continue
		}
		// Legacy BitEncoding stores seven bits per character, offset by one.
		bits |= uint32((r+127)&127) << count
		count += 7
		if count >= 8 {
			data = append(data, byte(bits))
			bits >>= 8
			count -= 8
		}
	}
	return data
}

// Field numbers are defined by Kotlin's metadata.proto, jvm_metadata.proto
// and jvm_module.proto. Keep nested messages as slices of one bounded buffer.
type wire []byte
type value struct {
	n    int
	data wire
}
type message map[int][]value

func (w wire) parse() message {
	if len(w) == 0 {
		return nil
	}
	m := message{}
	for fields := 0; len(w) != 0; fields++ {
		tag, n := binary.Uvarint(w)
		if n <= 0 || tag < 8 || fields > 32768 {
			return nil
		}
		w = w[n:]
		var v value
		switch tag & 7 {
		case 0, 2:
			size, n := binary.Uvarint(w)
			if n <= 0 {
				return nil
			}
			w = w[n:]
			if tag&7 == 0 {
				v.n = int(size)
			} else {
				if size > uint64(len(w)) {
					return nil
				}
				v.data = w[:size]
				w = w[size:]
			}
		case 1, 5:
			size := 8
			if tag&7 == 5 {
				size = 4
			}
			if len(w) < size {
				return nil
			}
			w = w[size:]
		default:
			return nil
		}
		key := int(tag >> 3)
		m[key] = append(m[key], v)
	}
	return m
}
func (m message) number(k, def int) int {
	if list := m[k]; len(list) > 0 {
		return list[0].n
	}
	return def
}
func (m message) blob(k int) wire {
	if list := m[k]; len(list) > 0 {
		return list[0].data
	}
	return nil
}
func (m message) ints(k int) []int {
	var out []int
	for _, v := range m[k] {
		if v.data == nil {
			out = append(out, v.n)
			continue
		}
		for w := v.data; len(w) > 0; {
			n, size := binary.Uvarint(w)
			if size <= 0 || len(out) > 65535 {
				return nil
			}
			out = append(out, int(n))
			w = w[size:]
		}
	}
	return out
}

var kotlinBuiltins = strings.Fields(`Any Nothing Unit Throwable Number Byte Double Float Int Long Short Boolean Char
 CharSequence String Comparable Enum Array ByteArray DoubleArray FloatArray IntArray LongArray ShortArray BooleanArray CharArray
 Cloneable Annotation collections/Iterable collections/MutableIterable collections/Collection collections/MutableCollection
 collections/List collections/MutableList collections/Set collections/MutableSet collections/Map collections/MutableMap
 collections/Map.Entry collections/MutableMap.MutableEntry collections/Iterator collections/MutableIterator
 collections/ListIterator collections/MutableListIterator`)

func stringTable(data wire, raw []string) []string {
	var names []string
	budget := 2 << 20
	for _, entry := range data.parse()[1] {
		r := entry.data.parse()
		count := r.number(1, 1)
		if count < 1 || count > 65536-len(names) {
			return nil
		}
		sub, replace := r.ints(4), r.ints(5)
		for i := 0; i < count; i++ {
			var name string
			if len(names) < len(raw) {
				name = raw[len(names)]
			}
			if j := r.number(2, -1); j >= 0 && j < len(kotlinBuiltins) {
				name = "kotlin/" + kotlinBuiltins[j]
			}
			if r[6] != nil {
				name = string(r.blob(6))
			}
			budget -= len(name)
			if budget < 0 {
				return nil
			}
			if len(sub) >= 2 && sub[0] >= 0 && sub[0] <= sub[1] {
				units := utf16.Encode([]rune(name))
				if sub[1] <= len(units) {
					name = string(utf16.Decode(units[sub[0]:sub[1]]))
				}
			}
			if len(replace) >= 2 {
				name = strings.ReplaceAll(name, string(rune(replace[0])), string(rune(replace[1])))
			}
			switch r.number(3, 0) {
			case 2:
				if len(name) >= 2 {
					name = name[1 : len(name)-1]
				}
				fallthrough
			case 1:
				name = strings.ReplaceAll(name, "$", ".")
			}
			names = append(names, name)
		}
	}
	return names
}

func (c *Catalog) module(data []byte) {
	if len(data) < 12 {
		return
	}
	n := int(binary.BigEndian.Uint32(data))
	if n < 2 || n > 16 {
		return
	}
	offset := 4 * (n + 1)
	if binary.BigEndian.Uint32(data[4:]) > 1 || binary.BigEndian.Uint32(data[8:]) >= 4 {
		offset += 4
	}
	if offset >= len(data) {
		return
	}
	module := wire(data[offset:]).parse()
	for _, part := range module[1] {
		item := part.data.parse()
		pkg := string(item.blob(1))
		if len(pkg) > 1024 {
			continue
		}
		add := func(owner, name string) {
			if name == "" || len(owner) > 1024 {
				return
			}
			if owner != "" {
				name = owner + "." + name
			}
			if !slices.Contains(c.parts[pkg], name) {
				c.parts[pkg] = append(c.parts[pkg], name)
			}
		}
		for _, v := range item[2] {
			add(pkg, string(v.data))
		}
		// @JvmPackageName relocates the class but not the Kotlin import
		// (e.g. kotlin.test.Test). A trailing run can share the last ID.
		ids := item.ints(6)
		for i, v := range item[5] {
			if len(ids) == 0 {
				break
			}
			id := ids[min(i, len(ids)-1)]
			if id >= 0 && id < len(module[3]) {
				add(string(module[3][id].data), string(v.data))
			}
		}
	}
}

func (c *Catalog) Parts(pkg string) []string {
	if c == nil {
		return nil
	}
	return c.parts[pkg]
}
