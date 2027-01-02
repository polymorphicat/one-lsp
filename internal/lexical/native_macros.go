package lexical

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

type nativeEvent struct {
	line        int
	name, value string // empty for use, "-" for close, namespace prefix for open
}

var singleIdentifier = regexp.MustCompile(`^[ \t]*([A-Za-z_][a-zA-Z_0-9]*)[ \t]*(?://.*)?\r?$`)
var namespaceOpen = regexp.MustCompile(`^(inline\s+)?namespace\s+([a-zA-Z_]\w*(?:::[a-zA-Z_]\w*)*)\s*\{\s*`)

// Namespace wrappers are often defined in a different header. Persist only
// the spelling and line, and resolve against the current include graph.
func (b *builder) nativeUses(root *ts.Node) []byte {
	return nativeNamespaceSource(root, b.src, func(n *ts.Node, repaired bool) {
		b.nativeEvents = append(b.nativeEvents, nativeEvent{int(n.StartPosition().Row), b.text(n), ""})
		if repaired {
			b.use(n, b.top, b.text(n), "")
		}
	})
}

// In an unexpanded header the grammar can consume the next namespace
// keyword as a declarator. Apply the same byte-preserving repair during
// indexing and during request-local member and prototype queries.
func nativeNamespaceSource(root *ts.Node, src []byte, visit func(*ts.Node, bool)) []byte {
	var repair []byte
	end := 0
	for raw := range bytes.Lines(src) {
		start := end
		end += len(raw)
		m := singleIdentifier.FindSubmatchIndex(bytes.TrimSuffix(raw, []byte{'\n'}))
		if m == nil {
			continue
		}
		begin, finish := uint(start+m[2]), uint(start+m[3])
		n := root.NamedDescendantForByteRange(begin, finish)
		if n == nil || n.StartByte() != begin || n.EndByte() != finish || unknownNativeCondition(n, src, nil) {
			continue
		}
		switch n.Kind() {
		case "identifier", "type_identifier", "namespace_identifier":
		default:
			continue
		}
		projected := root.HasError() && bytes.HasPrefix(bytes.TrimLeft(src[end:], " \t\n\r"), []byte("namespace "))
		if visit != nil {
			visit(n, projected)
		}
		if !projected {
			continue
		}
		if repair == nil {
			repair = bytes.Clone(src)
		}
		for i := begin; i < finish; i++ {
			repair[i] = ' '
		}
	}
	return repair
}

func retryNativeTree(p *ts.Parser, original *ts.Tree, source []byte) *ts.Tree {
	next := syntax.Parse(p, source)
	if next != nil && headerErrors(next.RootNode()) > headerErrors(original.RootNode()) {
		next.Close()
		return nil
	}
	return next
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
	b.define(name, b.top, 14, key)
	if !b.unknownC && n.Kind() == "preproc_def" {
		if body := namespaceBody(b.text(n.ChildByFieldName("value"))); body != "" {
			b.nativeEvents = append(b.nativeEvents, nativeEvent{int(name.StartPosition().Row), key, body})
		}
	}
	b.top.put(key, b.exports[key])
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

// A filtered on-demand search may omit even a workspace header. Before
// inferring that no competing declaration exists, require every visible
// manifest edge (including transitive and optional ones) to be loaded.
func (idx nativeLookup) headersLoaded(ctx context.Context, headers []*file, visible int) bool {
	if idx.manifestKnown == nil {
		return true
	}
	for i, h := range headers {
		if ctx != nil && ctx.Err() != nil {
			return false
		}
		imports := h.imports
		if i == 0 {
			imports = imports[:visible]
		}
		for _, spec := range imports {
			if path := idx.modulePath(h, spec, idx.knownModule); path != "" && idx.files[path] == nil {
				return false
			}
		}
	}
	return true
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
			if _, unknown := slices.BinarySearch(f.optional, i); unknown {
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
	if f.nativeDirectives == nil || !slices.ContainsFunc(headers, hasOptionalInclude) {
		return true
	}
	return slices.Contains(idx.walkHeaders(f, count, true), target)
}

func (idx nativeLookup) namespaceAt(f *file, line uint32) string {
	if f.nativeDirectives == nil || !slices.ContainsFunc(f.nativeEvents, func(e nativeEvent) bool { return e.value == "" && e.line < int(line) }) {
		return ""
	}
	defined := map[string]string{}
	visible := f.visibleImports(protocol.Position{Line: line})
	for _, h := range idx.walkHeaders(f, visible, true) {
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

// Namespace wrapper macros affect declarations inside their expansion.
// A macro definition itself always has preprocessor scope.
func (idx nativeLookup) matchesNativeName(h *file, found binding, name, key string) bool {
	prefix := idx.namespaceAt(h, found.span.Start.Line)
	if prefix != "" && slices.ContainsFunc(h.outline, func(s symbol) bool { return s.kind == 14 && s.span == found.span }) {
		prefix = ""
	}
	return prefix+name == key
}

func (idx nativeLookup) nativeDefinitions(f *file, use nativeUse) []protocol.Location {
	headers := idx.headersThrough(f, use.visible)
	for key := range use.names() {
		var target *file
		var span protocol.Range
		for _, h := range headers[1:] {
			for name := key; name != ""; {
				if found, ok := nativeExport(f, h, name); ok && idx.matchesNativeName(h, found, name, key) {
					if target != nil || found.module != "" {
						return nil
					}
					target, span = h, found.span
				}
				_, name, _ = strings.Cut(name, "::")
			}
		}
		if target != nil {
			if !idx.definiteHeader(f, target, use.visible, headers) {
				return nil
			}
			return []protocol.Location{{URI: target.uri, Range: span}}
		}
	}
	return nil
}

func hasOptionalInclude(f *file) bool { return f.nativeDirectives != nil && len(f.optional) > 0 }

// Resolve all exported spellings once per reverse query. A typedef may
// name the same field as a tag.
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

// Reverse lookup uses the same reference-specific visibility as definition.
func (idx nativeLookup) nativeReferences(f *file, defs []protocol.Location, names []string) func(ref) bool {
	cached := map[nativeUse]bool{}
	target := idx.files[protocol.FilePath(defs[0].URI)]
	return func(r ref) bool {
		t := r.target
		if t.module == "" {
			return slices.Contains(defs, protocol.Location{URI: f.uri, Range: t.span}) && f.validCPPCall(r.span.Start, f, t.span.Start)
		}
		if t.module != included {
			// An include directive targets a file, not an exported symbol.
			return defs[0].Range == (protocol.Range{}) && slices.Contains(defs, idx.resolve(f, r))
		}
		for _, name := range names {
			if !nativeNameMatches(t.name, name) {
				continue
			}
			if !f.validCPPCall(r.span.Start, target, defs[0].Range.Start) {
				return false
			}
			id := f.nativeUse(r)
			if found, ok := cached[id]; ok {
				return found
			}
			for _, candidate := range idx.nativeDefinitions(f, id) {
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
