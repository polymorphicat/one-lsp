package lexical

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

const conditionalMacro = "\x00conditional"

type nativeEvent struct {
	line        int
	name, value string // empty for use, "-" for close, namespace prefix for open
}

var singleIdentifier = regexp.MustCompile(`^[ \t]*([A-Za-z_][a-zA-Z_0-9]*)[ \t]*(?://.*)?\r?$`)
var namespaceOpen = regexp.MustCompile(`^(inline\s+)?namespace\s+([a-zA-Z_]\w*(?:::[a-zA-Z_]\w*)*)\s*\{\s*`)

// Namespace wrappers are often defined in a different header. Persist only
// the spelling and line, and resolve against the current include graph.
func (b *builder) nativeUses(root *ts.Node) []byte {
	var repair []byte
	start := 0
	for raw := range bytes.Lines(b.src) {
		m := singleIdentifier.FindSubmatchIndex(bytes.TrimSuffix(raw, []byte{'\n'}))
		if m != nil {
			begin, end := uint(start+m[2]), uint(start+m[3])
			n := root.NamedDescendantForByteRange(begin, end)
			if n != nil && n.StartByte() == begin && n.EndByte() == end && (n.Kind() == "identifier" || n.Kind() == "type_identifier" || n.Kind() == "namespace_identifier") {
				b.nativeEvents = append(b.nativeEvents, nativeEvent{int(n.StartPosition().Row), b.text(n), ""})
				// In an unexpanded header the grammar can consume the next
				// namespace keyword as the declarator of this identifier.
				// Preserve the macro use and all source coordinates.
				if root.HasError() && bytes.HasPrefix(bytes.TrimLeft(b.src[start+len(raw):], " \t\n\r"), []byte("namespace ")) {
					if repair == nil {
						repair = bytes.Clone(b.src)
					}
					for i := begin; i < end; i++ {
						repair[i] = ' '
					}
					b.use(n, b.top, b.text(n), "")
				}
			}
		}
		start += len(raw)
	}
	return repair
}

func namespaceBody(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\\\r\n", " "), "\\\n", " "))
	if s != "" && strings.Trim(s, "}\t \r\n") == "" {
		return "-"
	}
	var prefix string
	for s != "" {
		m := namespaceOpen.FindStringSubmatch(s)
		if len(m) == 0 {
			return ""
		}
		if m[1] == "" {
			prefix += m[2] + "::"
		}
		s = s[len(m[0]):]
	}
	return prefix
}

type branch struct{ group, arm uint }

// Macro replacement lists are opaque tokens. A member spelling there
// can hide a use from typed rename, including through a macro parameter.
var macroField = regexp.MustCompile(`(?:\.|->)\s*([a-zA-Z_]\w*)`)

func (b *builder) nativeMacro(n *ts.Node) {
	name := n.ChildByFieldName("name")
	if name == nil {
		return
	}
	if b.c != nil {
		value := b.text(n.ChildByFieldName("value"))
		// Bound scratch space on generated macros. A truncated list
		// cannot establish that any field rename is complete.
		const limit = 128
		uses := macroField.FindAllStringSubmatch(value, limit+1)
		if len(uses) > limit {
			b.c.untyped = append(b.c.untyped, "*")
		} else {
			for _, m := range uses {
				b.c.untyped = append(b.c.untyped, strings.Clone(m[1]))
			}
		}
	}
	key := b.text(name)
	_, prior := b.exports[key]
	b.define(name, b.top, 14, key)
	if n.Kind() == "preproc_def" {
		if body := namespaceBody(b.text(n.ChildByFieldName("value"))); body != "" {
			b.nativeEvents = append(b.nativeEvents, nativeEvent{int(name.StartPosition().Row), key, body})
		}
	}
	// Only sibling arms of the same #if group are alternatives. Unrelated
	// duplicate definitions and function overloads stay ambiguous.
	parent := n.Parent()
	if parent != nil {
		arm := parent.StartByte()
		for parent != nil && (parent.Kind() == "preproc_else" || parent.Kind() == "preproc_elif" || parent.Kind() == "preproc_elifdef") {
			parent = parent.Parent()
		}
		if parent != nil && (parent.Kind() == "preproc_if" || parent.Kind() == "preproc_ifdef") {
			if b.branches == nil {
				b.branches = map[string]branch{}
			}
			group := parent.StartByte()
			if prev, ok := b.branches[key]; prior && ok && prev.group == group && prev.arm != arm {
				b.exports[key] = binding{module: conditionalMacro, name: key}
				b.branches[key] = branch{group, arm}
			} else if !prior {
				b.branches[key] = branch{group, arm}
			} else {
				delete(b.branches, key)
			}
		}
	}
	if b.unknownC && b.exports[key].module == "" {
		b.exports[key] = binding{module: conditionalMacro, name: key}
	}
	b.top.put(key, b.exports[key])
}

func macroAlternatives(f *file, name string) []protocol.Location {
	var out []protocol.Location
	for _, decl := range f.outline {
		if decl.kind == 14 && decl.name == name {
			out = append(out, protocol.Location{URI: f.uri, Range: decl.span})
		}
	}
	return out
}

// Cache resolved edges for one request. A later edit, a different snapshot
// or a changed CMake search path can give the same header different edges.
// Store direct edges only, not a full transitive closure per source file.
type nativeLookup struct {
	*Index
	edges map[*file][]*file
}

func (idx nativeLookup) includes(f *file) []*file {
	if edges, ok := idx.edges[f]; ok {
		return edges
	}
	var edges []*file
	for _, spec := range f.imports {
		if h := idx.imported(f, spec); h != nil {
			edges = append(edges, h)
		}
	}
	if idx.edges != nil {
		idx.edges[f] = edges
	}
	return edges
}

func (idx nativeLookup) headers(start *file) []*file {
	return idx.headersThrough(start, len(start.imports))
}
func (idx nativeLookup) headersThrough(start *file, count int) []*file {
	return idx.walkHeaders(start, count, false)
}

// Possible paths can create conflicts. A unique target must also be
// reachable through a chain of definitely selected includes.
func (idx nativeLookup) walkHeaders(start *file, count int, definite bool) []*file {
	seen := map[*file]bool{start: true}
	files := []*file{start}
	for i := 0; i < len(files); i++ {
		current := files[i]
		limit := len(current.imports)
		if i == 0 {
			limit = count
		}
		deps := idx.selectedIncludes(current, limit, definite)
		for _, h := range deps {
			if !seen[h] {
				files = append(files, h)
				seen[h] = true
			}
		}
	}
	return files
}

func (idx nativeLookup) selectedIncludes(f *file, limit int, definite bool) []*file {
	filter := definite && hasOptionalInclude(f)
	if !filter && limit == len(f.imports) {
		return idx.includes(f)
	}
	var deps []*file
	for i, spec := range f.imports[:limit] {
		if filter {
			if _, unknown := slices.BinarySearch(f.c.optional, i); unknown {
				continue
			}
		}
		if h := idx.imported(f, spec); h != nil {
			deps = append(deps, h)
		}
	}
	return deps
}

func (idx nativeLookup) definiteHeader(f, target *file, count int, headers []*file) bool {
	if f.c == nil || !slices.ContainsFunc(headers, hasOptionalInclude) {
		return true
	}
	return slices.Contains(idx.walkHeaders(f, count, true), target)
}

func (idx nativeLookup) namespaceAt(f *file, line uint32) string {
	defined := map[string]string{}
	for _, h := range idx.headers(f) {
		for _, event := range h.nativeEvents {
			if event.value == "" || h == f && event.line >= int(line) {
				continue
			}
			if prev, ok := defined[event.name]; ok && prev != event.value {
				defined[event.name] = ""
			} else {
				defined[event.name] = event.value
			}
		}
	}
	var stack []string
	for _, event := range f.nativeEvents {
		if event.value != "" || event.line >= int(line) {
			continue
		}
		switch v := defined[event.name]; v {
		case "":
		case "-":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			stack = append(stack, v)
		}
	}
	return strings.Join(stack, "")
}

func (idx nativeLookup) nativeDefinitions(f *file, t binding, visible int) []protocol.Location {
	if t.module == conditionalMacro {
		if f.lang == "c" {
			return nil
		}
		return macroAlternatives(f, t.name)
	}
	if t.module != included {
		return nil
	}
	var out []protocol.Location
	headers := idx.headersThrough(f, visible)
	for _, h := range headers[1:] {
		name := t.name
		for {
			if found, ok := nativeExport(f, h, name); ok {
				if name == t.name || idx.namespaceAt(h, found.span.Start.Line)+name == t.name {
					if len(out) > 0 {
						return nil
					}
					switch found.module {
					case conditionalMacro:
						if f.lang == "c" {
							return nil
						}
						out = macroAlternatives(h, name)
					case "":
						out = []protocol.Location{{URI: h.uri, Range: found.span}}
					default:
						return nil
					}
				}
			}
			_, rest, ok := strings.Cut(name, "::")
			if !ok || rest == "" {
				break
			}
			name = rest
		}
	}
	if f.c != nil && len(out) > 0 && !idx.definiteHeader(f, idx.files[protocol.FilePath(out[0].URI)], visible, headers) {
		return nil
	}
	return out
}

func hasOptionalInclude(f *file) bool { return f.c != nil && len(f.c.optional) > 0 }

// Resolve all exported spellings once per reverse query. A typedef may
// name the same field as a tag, while a conditional macro has several arms.
func nativeSpellings(dst *file, span protocol.Range) []string {
	var names []string
	for _, sym := range dst.outline {
		if sym.span != span {
			continue
		}
		names = append(names, sym.name)
		if sym.kind == 8 && dst.c != nil {
			for key, t := range dst.exports {
				if t.module == "" && t.span == span && key != sym.name {
					names = append(names, key)
				}
			}
		}
	}
	return names
}

// An unresolved condition may link one use to multiple possible declarations.
// Reverse lookup keeps the use reachable from each arm without picking a winner.
func (idx nativeLookup) nativeReferences(f *file, defs []protocol.Location, names []string) func(ref) bool {
	type key struct {
		target  binding
		visible int
	}
	cached := map[key]bool{}
	return func(r ref) bool {
		t := r.target
		if t.module == "" {
			return slices.Contains(defs, protocol.Location{URI: f.uri, Range: t.span})
		}
		if t.module != included && t.module != conditionalMacro {
			// An include directive targets a file, not an exported symbol.
			return defs[0].Range == (protocol.Range{}) && slices.Contains(defs, idx.resolve(f, r))
		}
		for _, name := range names {
			if !nativeNameMatches(t.name, name) {
				continue
			}
			id := key{t, f.visibleImports(r.span.Start)}
			if found, ok := cached[id]; ok {
				return found
			}
			for _, candidate := range idx.nativeDefinitions(f, t, id.visible) {
				if slices.Contains(defs, candidate) {
					cached[id] = true
					return true
				}
			}
			cached[id] = false
			return false
		}
		return false
	}
}
