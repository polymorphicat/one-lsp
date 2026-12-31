package lexical

import (
	"context"
	"crypto/sha256"

	"strconv"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// This model is request-local. The ordinary index does not keep the types of
// fields, callback signatures or pointer aliases from every included header.
type cMembers struct {
	builder
	names, aliases map[string]cValue
	records        map[string]map[string]cValue
	wrappers       map[string]bool
}

type cValue struct {
	base     string
	pointers int
	callable bool
}

func (idx *Index) CCompletion(ctx context.Context, uri, text string, at protocol.Position, read func(string) []byte, last *NativeCompletionCache) ([]protocol.Completion, bool) {
	f := idx.files[protocol.FilePath(uri)]
	prefix, end, ok := protocol.CompletionPrefix(text, at)
	if !ok || f == nil || f.lang != "c" {
		return nil, false
	}
	start := end - len(prefix)
	before := strings.TrimRight(text[:start], " \t")
	if !strings.HasSuffix(before, "->") && !strings.HasSuffix(before, ".") {
		return nil, false
	}
	if len(text) > 4<<20 || ctx != nil && ctx.Err() != nil {
		return nil, true
	}
	// Normalize the partial name, including an empty trigger, so continuing
	// to type only filters the members of this particular receiver.
	src := []byte(text[:start] + "_" + text[end:])
	cache := NativeCompletionCache{offset: start, inputs: []nativeInput{{uri, sha256.Sum256(src)}}}
	// Dependencies precede their includers. Re-read overlays even on a cache
	// hit and never use a partial closure after reaching a request limit.
	seen := map[*file]bool{f: true}
	budget := (4 << 20) - len(src)
	var sources [][]byte
	var headers func(*file) bool
	headers = func(file *file) bool {
		for _, h := range (nativeLookup{Index: idx}).includes(file) {
			if seen[h] {
				continue
			}
			if len(seen) >= 64 || ctx != nil && ctx.Err() != nil {
				return false
			}
			seen[h] = true
			if !headers(h) {
				return false
			}
			data := read(protocol.FilePath(h.uri))
			budget -= len(data)
			if budget < 0 || data == nil {
				return false
			}
			cache.inputs = append(cache.inputs, nativeInput{h.uri, sha256.Sum256(data)})
			sources = append(sources, data)
		}
		return true
	}
	if !headers(f) {
		return nil, false
	}
	if last.matches(&cache) {
		return last.filter(prefix), true
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.c")) != nil {
		return nil, false
	}
	tree, src := idx.parseTree(p, src, "c", protocol.FilePath(uri))
	if tree == nil {
		return nil, false
	}
	defer tree.Close()
	id := tree.RootNode().NamedDescendantForByteRange(uint(start), uint(start+1))
	if id == nil || id.Kind() != "field_identifier" || id.Parent() == nil || id.Parent().Kind() != "field_expression" {
		return nil, false
	}
	m := cMembers{
		names: map[string]cValue{}, aliases: map[string]cValue{},
		records: map[string]map[string]cValue{}, wrappers: map[string]bool{},
	}
	for i, data := range sources {
		if ctx != nil && ctx.Err() != nil {
			return nil, true
		}
		header, data := idx.parseTree(p, data, "c", protocol.FilePath(cache.inputs[i+1].uri))
		if header == nil {
			return nil, false
		}
		m.src = data
		m.collect(header.RootNode(), uint(len(data)), 0)
		header.Close()
	}
	m.src = src
	m.collect(tree.RootNode(), uint(start), 0)
	fields, owner := m.fields(id.Parent(), 0)
	for name := range fields {
		cache.members = append(cache.members, protocol.Completion{Label: name, Detail: owner, Kind: 5})
	}
	last.remember(ctx, cache)
	return cache.filter(prefix), true
}

// Descend into just the enclosing blocks. A later local or a declaration
// in a sibling block must not shadow the receiver at the cursor.
func (m *cMembers) collect(n *ts.Node, at uint, depth int) {
	if n == nil || depth > 96 || n.StartByte() > at {
		return
	}
	inside := at < n.EndByte()
	switch n.Kind() {
	case "translation_unit", "declaration_list", "linkage_specification", "parameter_list",
		"preproc_if", "preproc_ifdef", "preproc_else", "preproc_elif", "preproc_elifdef":
	case "preproc_function_def":
		params := n.ChildByFieldName("parameters")
		if params != nil && params.NamedChildCount() == 1 && strings.TrimSpace(m.text(n.ChildByFieldName("value"))) == m.text(params.NamedChild(0)) {
			m.wrappers[m.text(n.ChildByFieldName("name"))] = true
		}
		return
	case "struct_specifier", "union_specifier":
		m.base(n, depth)
		return
	case "function_definition", "declaration", "type_definition", "parameter_declaration":
		values := m.names
		if n.Kind() == "type_definition" {
			values = m.aliases
		}
		m.declare(n, values, at, depth)
		if inside && n.Kind() == "function_definition" {
			_, params := declarator(n.ChildByFieldName("declarator"))
			m.collect(params, at, depth+1)
			m.collect(n.ChildByFieldName("body"), at, depth+1)
		}
		return
	case "compound_statement", "for_statement", "if_statement", "else_clause", "while_statement",
		"do_statement", "switch_statement", "case_statement", "labeled_statement":
		if !inside {
			return
		}
	default:
		return
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		c := n.NamedChild(i)
		if c.StartByte() > at {
			break
		}
		m.collect(c, at, depth+1)
	}
}

func (m *cMembers) base(n *ts.Node, depth int) cValue {
	if n == nil || depth > 96 {
		return cValue{}
	}
	switch n.Kind() {
	case "type_identifier":
		return m.aliases[m.text(n)]
	case "macro_type_specifier":
		// Only unwrap a declared one-parameter identity macro.
		if m.wrappers[m.text(n.ChildByFieldName("name"))] {
			return m.base(n.ChildByFieldName("type"), depth+1)
		}
	case "type_descriptor":
		t := m.base(n.ChildByFieldName("type"), depth+1)
		for d := n.ChildByFieldName("declarator"); d != nil; d = d.ChildByFieldName("declarator") {
			if d.Kind() != "abstract_pointer_declarator" {
				return cValue{}
			}
			t.pointers++
		}
		return t
	case "struct_specifier", "union_specifier":
		key := m.cTag(n)
		if body := n.ChildByFieldName("body"); body != nil {
			if key == "" {
				key = "anonymous " + strconv.Itoa(len(m.records))
			}
			fields := map[string]cValue{}
			if _, conflict := m.records[key]; conflict {
				m.records[key] = nil
				return cValue{}
			}
			m.records[key] = fields
			for i, count := uint(0), body.NamedChildCount(); i < count; i++ {
				if field := body.NamedChild(i); field.Kind() == "field_declaration" {
					m.declare(field, fields, field.EndByte(), depth+1)
				}
			}
		}
		return cValue{base: key}
	}
	return cValue{}
}

func (m *cMembers) declare(n *ts.Node, values map[string]cValue, at uint, depth int) {
	base := m.base(n.ChildByFieldName("type"), depth+1)
	for i, count := uint(0), n.ChildCount(); i < count; i++ {
		if n.FieldNameForChild(uint32(i)) != "declarator" {
			continue
		}
		t := base
		for d := n.Child(i); d != nil && d.StartByte() <= at; {
			switch d.Kind() {
			case "identifier", "field_identifier", "type_identifier":
				values[m.text(d)] = t
			case "pointer_declarator", "array_declarator":
				if !t.callable {
					t.pointers++
				}
			case "function_declarator":
				t.callable = true
			case "parenthesized_declarator":
				// A calling-convention macro before *callback may be
				// an ERROR sibling. Follow only the actual declarator.
				d = d.NamedChild(0)
				if d != nil && d.IsError() {
					d = d.NextNamedSibling()
				}
				continue
			}
			d = d.ChildByFieldName("declarator")
		}
	}
}

func (m *cMembers) fields(n *ts.Node, depth int) (map[string]cValue, string) {
	t := m.expression(n.ChildByFieldName("argument"), depth+1)
	arrow := m.text(n.ChildByFieldName("operator")) == "->"
	if t.callable || t.pointers > 1 || arrow != (t.pointers == 1) {
		return nil, ""
	}
	return m.records[t.base], t.base
}

func (m *cMembers) expression(n *ts.Node, depth int) cValue {
	if n == nil || depth > 48 {
		return cValue{}
	}
	switch n.Kind() {
	case "identifier":
		return m.names[m.text(n)]
	case "field_expression":
		fields, _ := m.fields(n, depth)
		return fields[m.text(n.ChildByFieldName("field"))]
	case "parenthesized_expression":
		return m.expression(n.NamedChild(0), depth+1)
	case "cast_expression":
		return m.base(n.ChildByFieldName("type"), depth+1)
	case "call_expression":
		t := m.expression(n.ChildByFieldName("function"), depth+1)
		if t.callable {
			t.callable = false
			return t
		}
	case "pointer_expression", "subscript_expression":
		t := m.expression(n.ChildByFieldName("argument"), depth+1)
		if m.text(n.ChildByFieldName("operator")) == "&" {
			t.pointers++
		} else if t.pointers > 0 {
			t.pointers--
		} else {
			return cValue{}
		}
		return t
	}
	return cValue{}
}
