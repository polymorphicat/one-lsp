package lexical

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A header may put a visibility attribute between "class" and its name,
// or surround declarations with an optional inline namespace. Preserve
// spelling offsets and inspect only definitions from the visible include
// graph. These projections never select a preprocessor branch.
type cppProjection struct {
	nativeLookup
	files     []*file
	read      func(string) []byte
	remaining int
	sources   map[*file][]byte
	checked   map[string]cppMarker
}
type cppMarker struct {
	owner     *file
	line      uint32
	specifier bool
	namespace bool
	opens     bool
}

var cppBeforeNamespace = regexp.MustCompile(`(?m)^[ \t]*([a-zA-Z_]\w*)[ \t]*\r?\n[ \t]*namespace\b`)
var cppClassAttr = regexp.MustCompile(`\b(?:class|struct)[ \t]+([A-Za-z_]\w*)[ \t]+(?:([A-Za-z_]\w*)[ \t]+)?[A-Za-z_]\w*\s*(?:final\s*)?[{:<>]`)
var cppExternTemplate = regexp.MustCompile(`(?m)^[ \t]*(extern)[ \t]+template[ \t\r\n]+[a-zA-Z_]`)
var cppVariablePrefix = regexp.MustCompile(`(?m)^[ \t]*([A-Z_][A-Z_0-9]+)\s+(?:static\s+)?[a-zA-Z_]\w*::`)
var cppFunctionSuffix = regexp.MustCompile(`\)\s+([A-Z_][A-Z_0-9]+)(?:\s+([A-Z_][A-Z_0-9]+))?\s*;`)
var cppFunctionPrefix = regexp.MustCompile(`(?m)^[ \t]*([A-Z_][A-Z_0-9]+)[ \t]+[a-zA-Z_]\w*[ \t]+[a-zA-Z_]\w*[ \t]*\(`)
var cppBenignMacro = regexp.MustCompile(`^(?:\[\[[a-zA-Z_]\w*(?:::[a-zA-Z_]\w*)*\]\]|__attribute__\s*\(\([a-zA-Z_]\w*\)\)|__declspec\s*\(empty_bases\)|constinit|inline\s+namespace\s+[a-zA-Z_]\w*\s*\{|\})?$`)

func (q *cppCompletion) projection(u *cppUnit, visible int, read func(string) []byte) *cppProjection {
	return &cppProjection{
		nativeLookup: q.nativeLookup, files: q.headersThrough(u.file, visible),
		read: read, remaining: 4<<20 - len(u.src),
		sources: map[*file][]byte{u.file: u.src}, checked: map[string]cppMarker{},
	}
}

// Charge each file to the request once, including the definitions used
// to repair a declaration. The raw bytes are never put in the index.
func (p *cppProjection) source(h *file) []byte {
	if src, ok := p.sources[h]; ok {
		return src
	}
	if p.remaining < 0 {
		return nil
	}
	src := p.read(protocol.FilePath(h.uri))
	p.remaining -= len(src)
	if p.remaining < 0 {
		return nil
	}
	p.sources[h] = src
	return src
}

func (p *cppProjection) project(u *cppUnit) []byte {
	if !u.partial && !cppClassAttr.Match(u.src) {
		return u.src
	}
	var out []byte
	local := map[string]cppMarker{}
	mask := func(begin, end int, line uint32, method, namespace bool) {
		name := string(u.src[begin:end])
		marker, known := p.checked[name]
		if !known {
			marker = p.marker(name, 0)
			p.checked[name] = marker
		}
		// Header-local specifiers often end in #undef. Never export these
		// markers or use one after a possible undefinition.
		if !namespace && marker.owner == nil && !bytes.Contains(u.src[:begin], []byte("undef")) {
			m, ok := local[name]
			if !ok {
				if !slices.ContainsFunc(p.files, func(h *file) bool { _, exists := h.exports[name]; return exists }) {
					m = p.readMarker(u.file, name, 0, true)
				}
				local[name] = m
			}
			marker = m
		}
		if marker.owner == nil || method != marker.specifier || !namespace && marker.namespace {
			return
		}
		if marker.owner == u.file {
			if marker.line >= line {
				return
			}
		} else {
			imports := u.visibleImports(protocol.Position{Line: line})
			if !slices.Contains(p.walkHeaders(u.file, imports, true), marker.owner) {
				return
			}
		}
		if out == nil {
			out = bytes.Clone(u.src)
		}
		for i := begin; i < end; i++ {
			out[i] = ' '
		}
	}
	for _, e := range u.nativeEvents {
		if e.value != "" || e.line < 0 {
			continue
		}
		pos := protocol.Position{Line: uint32(e.line)}
		off, ok := protocol.Offset(string(u.src), pos)
		if !ok {
			continue
		}
		line, _, _ := bytes.Cut(u.src[off:], []byte{'\n'})
		m := singleIdentifier.FindSubmatchIndex(line)
		if m != nil && string(line[m[2]:m[3]]) == e.name {
			mask(off+m[2], off+m[3], pos.Line, false, true)
		}
	}
	// A standalone marker inside an unresolved conditional is absent
	// from nativeEvents. A verified inline namespace wrapper may be
	// masked on both arms without choosing either configuration.
	if u.partial {
		for _, m := range cppBeforeNamespace.FindAllSubmatchIndex(u.src, 128) {
			name := string(u.src[m[2]:m[3]])
			marker, ok := p.checked[name]
			if !ok {
				marker = p.marker(name, 0)
				p.checked[name] = marker
			}
			if marker.opens {
				mask(m[2], m[3], u.pos(m[2]).Line, false, true)
			}
		}
	}
	for _, m := range cppClassAttr.FindAllSubmatchIndex(u.src, 128) {
		line := u.pos(m[2]).Line
		mask(m[2], m[3], line, false, false)
		if m[4] >= 0 {
			mask(m[4], m[5], line, false, false)
		}
	}
	// Some portability headers select constexpr or nothing at the start of a method.
	// Only the spelling and arity are used for this projection.
	if u.partial {
		// Tree-sitter may swallow a preceding namespace while recovering
		// from explicit instantiation declarations. Preserve the template
		// tokens but ignore extern for this declaration-only projection.
		for _, m := range cppExternTemplate.FindAllSubmatchIndex(u.src, 128) {
			if out == nil {
				out = bytes.Clone(u.src)
			}
			for i := m[2]; i < m[3]; i++ {
				out[i] = ' '
			}
		}
		for _, pattern := range []*regexp.Regexp{cppVariablePrefix, cppFunctionSuffix} {
			for _, m := range pattern.FindAllSubmatchIndex(u.src, 128) {
				for i := 2; i < len(m) && m[i] >= 0; i += 2 {
					mask(m[i], m[i+1], u.pos(m[i]).Line, false, false)
				}
			}
		}
		for _, m := range cppFunctionPrefix.FindAllSubmatchIndex(u.src, 128) {
			mask(m[2], m[3], u.pos(m[2]).Line, true, false)
		}
	}
	if out == nil {
		return u.src
	}
	return out
}

func (p *cppProjection) marker(name string, depth int) cppMarker {
	if depth > 1 || name == "final" || len(name) > 256 {
		return cppMarker{}
	}
	var m cppMarker
	for _, h := range p.files {
		if _, ok := h.exports[name]; !ok {
			continue
		}
		if m.owner != nil {
			return cppMarker{}
		}
		m.owner = h
	}
	if m.owner == nil {
		return cppMarker{}
	}
	return p.readMarker(m.owner, name, depth, false)
}

func (p *cppProjection) readMarker(owner *file, name string, depth int, local bool) cppMarker {
	m := cppMarker{owner: owner}
	src := p.source(m.owner)
	if len(src) == 0 {
		return cppMarker{}
	}
	count := 0
	attribute := false
	for _, s := range m.owner.outline {
		if s.name != name {
			continue
		}
		if s.kind != 14 || count > 8 {
			return cppMarker{}
		}
		off, ok := protocol.Offset(string(src), s.span.Start)
		if !ok || !bytes.HasPrefix(src[off:], []byte(name)) {
			return cppMarker{}
		}
		rest := src[off+len(name):]
		raw, next, _ := bytes.Cut(rest, []byte{'\n'})
		if bytes.Equal(bytes.TrimSpace(raw), []byte{'\\'}) {
			raw, _, _ = bytes.Cut(next, []byte{'\n'})
		}
		value, _, _ := strings.Cut(string(raw), "//")
		value = strings.TrimSpace(value)
		switch {
		case value == "constexpr":
			m.specifier = true
		case cppBenignMacro.MatchString(value):
			if value != "" {
				attribute = true
			}
			if strings.HasPrefix(value, "inline") || value == "}" {
				opens := value != "}"
				if m.namespace && opens != m.opens {
					return cppMarker{}
				}
				m.namespace, m.opens = true, opens
			}
		case macroIdentifier(value):
			// An annotation may forward to another annotation in an
			// earlier header. Reject further nesting or structural bodies.
			next := p.marker(value, depth+1)
			if next.owner == nil || next.specifier || next.namespace || next.owner == owner && next.line >= s.span.Start.Line {
				return cppMarker{}
			}
			if next.owner != owner && !slices.Contains(p.walkHeaders(owner, owner.visibleImports(s.span.Start), true), next.owner) {
				return cppMarker{}
			}
			attribute = true
		default:
			return cppMarker{}
		}
		if m.specifier && attribute {
			return cppMarker{}
		}
		m.line = max(m.line, s.span.Start.Line)
		count++
	}
	active, exported := m.owner.exports[name]
	if count == 0 || count == 1 && (!exported && !local || exported && active.module != "") {
		return cppMarker{}
	}
	return m
}
