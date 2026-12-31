package jvm

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/jar"
)

func selection(s *symbol, line uint32, text string, offset int) {
	if offset < 0 || offset > len(text) {
		return
	}
	start := uint32(len(utf16.Encode([]rune(text[:offset]))))
	s.selection = Range{Start: Position{Line: line, Character: start}, End: Position{Line: line, Character: start + uint32(len(utf16.Encode([]rune(s.name))))}}
	s.extent = s.selection
}

func rawType(typ string) string {
	name, _, _ := strings.Cut(typ, "<")
	return strings.TrimSuffix(name, "?")
}

func (lib *library) kotlinDocument(c jar.Class, archive string, java *api) *api {
	k := c.Kotlin
	if k == nil {
		return nil
	}
	_, name := split(c.Name)
	f := &file{uri: strings.TrimSuffix(lib.classes.URI(c.Name), ".java") + ".kt", pkg: k.Package, kotlin: true, lib: lib, archive: archive, facade: name}
	doc := &api{uri: f.uri, name: c.Name, members: map[string][]*symbol{}}
	var text strings.Builder
	fmt.Fprintf(&text, "// Kotlin signatures from %s (method bodies omitted)\n", archive)
	line := uint32(1)
	if k.Package != "" {
		fmt.Fprintf(&text, "package %s\n\n", k.Package)
		line += 2
	}
	indent := ""
	if !k.Facade {
		t := &symbol{file: f, owner: k.Package, kind: java.typ.kind, name: name, bases: c.Bases, signature: k.Declaration, static: k.Singleton, link: java.typ}
		java.typ.link = t
		doc.typ = t
		selection(t, line, k.Declaration, strings.Index(k.Declaration, " "+name)+1)
		fmt.Fprintln(&text, k.Declaration+" {")
		line++
		indent = "    "
	}
	for _, m := range k.Members {
		s := &symbol{file: f, kind: method, name: m.Name, signature: m.Signature, extension: rawType(m.Receiver), minArgs: m.MinArgs, maxArgs: len(m.Params), params: m.Params, mutable: m.Mutable, owner: c.Name, static: k.Facade || k.Singleton}
		s.setType(m.Type)
		s.resultParam = uint16(slices.Index(k.Parameters, s.typ) + 1)
		if k.Facade {
			s.kind = function
			s.owner = k.Package
		}
		if m.Vararg {
			s.maxArgs = -1
		}
		marker := m.Name + "("
		if m.Property {
			s.kind = field
			marker = m.Name + ":"
		}
		if m.Alias {
			s.kind = class
			marker = "typealias " + m.Name
		}
		pos := strings.Index(m.Signature, marker)
		if m.Alias {
			pos += len("typealias ")
		}
		if pos < 0 {
			continue
		}
		selection(s, line, indent+m.Signature, len(indent)+pos)
		fmt.Fprintln(&text, indent+m.Signature)
		line++
		// Link both source views using the JVM name and descriptor. Never
		// pick an arbitrary overload when metadata omits its descriptor.
		for _, other := range java.members[m.JVMName] {
			if other.name != m.JVMName {
				continue
			}
			if m.Descriptor != "" {
				if other.descriptor != m.Descriptor {
					continue
				}
			} else if !m.Property {
				arity := len(m.Params)
				if m.Receiver != "" {
					arity++
				}
				if m.Suspend {
					arity++
				}
				if len(other.params) != arity {
					continue
				}
				fits := true
				for i, param := range m.Params {
					j := i
					if m.Receiver != "" {
						j++
					}
					if simpleType(rawType(param)) != simpleType(other.params[j]) {
						fits = false
						break
					}
				}
				if !fits && len(java.members[m.JVMName]) > 1 {
					continue
				}
			}
			if s.link != nil {
				s.link = nil
				break
			}
			s.link = other
		}
		if s.link != nil {
			s.link.link = s
		}
		if m.SetterName != "" {
			for _, setter := range java.members[m.SetterName] {
				if setter.descriptor == m.SetterDescriptor {
					setter.link = s
				}
			}
		}
		doc.members[s.name] = append(doc.members[s.name], s)
	}
	if !k.Facade {
		text.WriteString("}\n")
	}
	doc.text = text.String()
	doc.weight = 2*len(doc.text) + 512*(1+len(k.Members))
	return doc
}

func (idx *Index) packageParts(f *file, pkg string, visit func(*api)) {
	idx.visitParts(f, pkg, "", visit)
}

// The stdlib splits large packages over many file facades. Remember which
// names each part exports to avoid thrashing the bounded signature cache.
func (idx *Index) visitParts(f *file, pkg, name string, visit func(*api)) {
	lib := idx.binding(f)
	if lib == nil || !f.kotlin {
		return
	}
	for _, part := range lib.classes.Parts(pkg) {
		id := lib.classes.URI(part)
		if id == "" {
			continue
		}
		cache := lib.libraryCache
		known := cache.exports[id]
		if name != "" && known != nil && !known[name] {
			continue
		}
		doc := lib.load(part)
		if doc != nil && doc.kt != nil && doc.kt.typ == nil {
			if known == nil && cache.exportWeight < 1<<20 {
				known = map[string]bool{}
				weight := len(id) + 128
				for member := range doc.kt.members {
					known[member] = true
					weight += len(member) + 48
				}
				if cache.exportWeight+weight <= 1<<20 {
					cache.exports[id] = known
					cache.exportWeight += weight
				}
			}
			visit(doc.kt)
		}
	}
}
func (idx *Index) packageMembers(f *file, pkg, name string) []*symbol {
	var out []*symbol
	idx.visitParts(f, pkg, name, func(doc *api) { out = append(out, doc.members[name]...) })
	return out
}

func sameDeclaration(a, b *symbol) bool {
	return a == b || a.location() == b.location() || a.link != nil && a.link.location() == b.location() || b.link != nil && b.link.location() == a.location()
}
