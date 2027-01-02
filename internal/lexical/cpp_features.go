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

// Re-evaluate a conditional export in the current include graph. A cached
// file cannot embed a choice depending on an editable configuration header.
// Require a unique writer reachable before the condition, and stop at an
// optional path or a dependency cycle. Only definition queries use this view.
type cppFeatures struct {
	*cppProjection
	ctx     context.Context
	writers map[string][]*file
	parsed  map[*file]*nativeConditions
	order   map[*file]cppIncludeOrder
	initial nativeConditions
	steps   int
}

var cppUndef = regexp.MustCompile("(?m)^[ \t]*#[ \t]*undef[ \t]+([A-Za-z_]\\w*)")
var cppWrite = regexp.MustCompile("(?m)^[ \t]*#[ \t]*(?:define|undef)[ \t]+([A-Za-z_]\\w*)")

// An earlier sibling include can also supply a macro. Track the first
// visit in source order. Only a completed, unconditional inclusion can
// establish a value in a later sibling. A cycle cannot prove one.
type cppIncludeOrder struct {
	first, last int
	optional    bool
}

func (q *cppFeatures) visit(f *file, limit int, optional bool) {
	if _, seen := q.order[f]; seen {
		return
	}
	order := cppIncludeOrder{first: len(q.order) + 1, optional: optional}
	q.order[f] = order
	for i, spec := range f.imports[:limit] {
		if h := q.imported(f, spec); h != nil {
			_, maybe := slices.BinarySearch(f.optional, i)
			q.visit(h, len(h.imports), optional || maybe)
		}
	}
	order.last = len(q.order)
	q.order[f] = order
}

// The shared syntax index stores only settings common to all includers.
// A definition request has one particular translation unit. Retain its
// flags and leading local directives without changing the shared header.
// A directive between includes can affect only some paths. In that case
// neither the leading definition nor the initial flag is reliable.
func (q *cppFeatures) callerSettings(f *file, src []byte, visible int) bool {
	q.initial.flags = q.flagsFor(protocol.FilePath(f.uri))
	if f.nativeDirectives == nil || len(f.includeLines) < visible {
		return false
	}
	last, ok := protocol.Offset(string(src), protocol.Position{Line: f.includeLines[visible-1]})
	if !ok || !cppWrite.Match(src[:last]) {
		return ok
	}
	first, ok := protocol.Offset(string(src), protocol.Position{Line: f.includeLines[0]})
	if !ok || first > last {
		return false
	}
	if cppWrite.Match(src[:first]) {
		q.initial.src = src
		if !q.initial.parseCPP(first) {
			return false
		}
	}
	if first < last {
		writes := cppWrite.FindAllSubmatch(src[first:last], 1025)
		if len(writes) > 1024 {
			return false
		}
		for _, m := range writes {
			if q.initial.local == nil {
				q.initial.local = map[string]macroSetting{}
			}
			q.initial.local[string(m[1])] = macroSetting{unknown: true}
		}
	}
	return true
}

func (q *cppFeatures) indexWriters() bool {
	q.writers = map[string][]*file{}
	remaining := 16384
	for _, h := range q.files[1:] {
		if q.ctx != nil && q.ctx.Err() != nil {
			return false
		}
		track := func(name string) {
			files := q.writers[name]
			if len(files) == 0 || files[len(files)-1] != h {
				remaining--
				q.writers[name] = append(files, h)
			}
		}
		for _, sym := range h.outline {
			if sym.kind == 14 {
				track(sym.name)
				if remaining < 0 {
					return false
				}
			}
		}
		// A standalone #undef need not have an exported declaration.
		// Text can only shortlist a file, never prove a definition.
		src := q.source(h)
		if src == nil {
			return false
		}
		if bytes.Contains(src, []byte("undef")) {
			writes := cppUndef.FindAllSubmatch(src, remaining+1)
			if len(writes) > remaining {
				return false
			}
			for _, m := range writes {
				track(string(m[1]))
			}
		}
	}
	return true
}

func (q *cppFeatures) inherited(f *file, name string, line uint32) (macroSetting, bool) {
	uncertain := macroSetting{unknown: true}
	candidates := q.writers[name]
	var owner *file
	if len(candidates) > 0 && !(len(candidates) == 1 && candidates[0] == f) {
		q.steps--
		if q.steps < 0 {
			return uncertain, false
		}
		count := f.visibleImports(protocol.Position{Line: line})
		headers := q.headersThrough(f, count)
		for _, h := range candidates {
			if h == f {
				continue
			}
			if slices.Contains(headers, h) {
				if !q.definiteHeader(f, h, count, headers) {
					return uncertain, false
				}
			} else {
				order := q.order[h]
				if order.last >= q.order[f].first {
					continue
				}
				if order.optional || q.initial.local[name].unknown {
					return uncertain, false
				}
			}
			if owner != nil {
				return uncertain, false
			}
			owner = h
		}
	}
	if owner == nil {
		if f == q.files[0] {
			// The caller's own pass already tracks its directives in order.
			if q.initial.flags == nil {
				return macroSetting{}, false
			}
			m, ok := q.initial.flags.macros[name]
			return m, ok
		}
		return q.initial.macro(name)
	}
	pp := q.conditions(owner, -1)
	if pp == nil {
		return uncertain, false
	}
	m, ok := pp.local[name]
	return m, ok && !m.unknown
}

func (q *cppFeatures) conditions(f *file, limit int) *nativeConditions {
	if pp, ok := q.parsed[f]; ok {
		return pp
	}
	if len(q.parsed) >= 32 || q.ctx != nil && q.ctx.Err() != nil {
		return nil
	}
	q.parsed[f] = nil
	pp := &nativeConditions{src: q.source(f), inherited: func(name string, line uint32) (macroSetting, bool) {
		return q.inherited(f, name, line)
	}}
	if !pp.parseCPP(limit) {
		return nil
	}
	q.parsed[f] = pp
	return pp
}

func (pp *nativeConditions) parseCPP(limit int) bool {
	if len(pp.src) == 0 {
		return false
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.cpp")) != nil {
		return false
	}
	tree := syntax.Parse(p, pp.src)
	if tree == nil {
		return false
	}
	defer tree.Close()
	if limit < 0 {
		limit = len(pp.src)
	}
	if !pp.apply(p, tree.RootNode(), limit) {
		return false
	}
	if pp.active == nil {
		pp.active = pp.src
	}
	return true
}

func (h *file) declaresMacro(name string) bool {
	if _, ok := h.exports[name]; !ok {
		return false
	}
	return slices.ContainsFunc(h.outline, func(s symbol) bool { return s.kind == 14 && s.name == name })
}

// A command-line value can make a type alias look unconditional in a
// separately indexed header. An earlier include can replace that value.
func (h *file) featureType(name string) bool {
	_, ok := h.exports[name]
	if !ok {
		return false
	}
	return slices.ContainsFunc(h.outline, func(s symbol) bool { return s.kind == 5 && s.name == name })
}

// The grammar can treat an attribute or a token-pasting wrapper as the
// function's name. Check an actual invocation before accepting a macro
// instead of the recovered declaration. Never jump from comments or literals.
func (q *cppFeatures) activeSite(f *file, name string, off int, macro, function bool) bool {
	pp := q.conditions(f, off)
	if pp == nil || pp.active[off] != pp.src[off] {
		return false
	}
	if _, changed := pp.local[name]; macro && changed {
		return false
	}
	p := ts.NewParser()
	defer p.Close()
	if p.SetLanguage(Grammar("unit.cpp")) != nil {
		return false
	}
	tree := syntax.Parse(p, pp.active)
	if tree == nil {
		return false
	}
	defer tree.Close()
	id := tree.RootNode().NamedDescendantForByteRange(uint(off), uint(off+1))
	if id == nil || unknownNativeCondition(id, pp.active, nil) {
		return false
	}
	if !macro {
		return true
	}
	if id.Kind() != "identifier" && id.Kind() != "field_identifier" && id.Kind() != "type_identifier" || id.Utf8Text(pp.active) != name {
		return false
	}
	for n := id.Parent(); n != nil; n = n.Parent() {
		switch n.Kind() {
		case "preproc_def", "preproc_function_def", "preproc_call", "preproc_include":
			return false
		}
	}
	return !function || bytes.HasPrefix(bytes.TrimLeft(pp.active[id.EndByte():], " \t\r\n"), []byte("("))
}

func (idx *Index) cppFeatureDefinition(ctx context.Context, f *file, at protocol.Position, read func(string) []byte) (protocol.Location, bool) {
	var empty protocol.Location
	if len(f.imports) == 0 {
		return empty, false
	}
	r, ok := f.refAt(at)
	if ok && r.target.module != included && !(f.partial && r.target.module == "" && r.span == r.target.span) {
		return empty, false
	}
	visible := f.visibleImports(at)
	if visible == 0 {
		return empty, false
	}
	key := r.target.name
	var src []byte
	var off int
	if key == "" {
		src = read(protocol.FilePath(f.uri))
		if len(src) > 1<<20 {
			return empty, false
		}
		atByte, valid := protocol.Offset(string(src), at)
		if !valid || atByte >= len(src) || !cppWord(src[atByte]) {
			return empty, false
		}
		off = atByte
		for off > 0 && cppWord(src[off-1]) {
			off--
		}
		end := atByte + 1
		for end < len(src) && cppWord(src[end]) {
			end++
		}
		key = string(src[off:end])
	}
	if key == "" || len(key) > 256 {
		return empty, false
	}
	lookup := nativeLookup{Index: idx, edges: map[*file][]*file{}}
	headers := lookup.headersThrough(f, visible)
	if len(headers) > 192 {
		return empty, false
	}
	// Macro expansion precedes ordinary lookup, so a recovered function
	// with the same name cannot compete with an active directive.
	var owner *file
	macro := false
	for _, h := range headers[1:] {
		if h.declaresMacro(key) {
			if owner != nil {
				return empty, true
			}
			owner, macro = h, true
		}
	}
	if owner == nil && r.target.module == included {
		for _, h := range headers[1:] {
			if _, found := h.exports[key]; !found {
				continue
			}
			if owner != nil {
				return empty, false
			}
			owner = h
		}
		if owner != nil && !owner.featureType(key) && (owner.exports[key].module != ambiguous || !strings.Contains(key, "::")) {
			return empty, false
		}
	}
	if owner == nil || !lookup.definiteHeader(f, owner, visible, headers) {
		return empty, false
	}
	if src == nil {
		src = read(protocol.FilePath(f.uri))
		if len(src) > 1<<20 {
			return empty, false
		}
		var valid bool
		off, valid = protocol.Offset(string(src), at)
		if !valid || off >= len(src) {
			return empty, false
		}
	}
	q := cppFeatures{
		cppProjection: &cppProjection{
			nativeLookup: lookup, files: headers, read: read,
			remaining: 4<<20 - len(src), sources: map[*file][]byte{f: src},
		},
		ctx: ctx, parsed: map[*file]*nativeConditions{}, order: map[*file]cppIncludeOrder{}, steps: 512,
	}
	if !macro && !bytes.Contains(q.source(owner), []byte("#")) {
		return empty, false
	}
	if !q.callerSettings(f, src, visible) || !q.indexWriters() {
		return empty, false
	}
	q.visit(f, visible, false)
	pp := q.conditions(owner, -1)
	if pp == nil || q.steps < 0 {
		return empty, false
	}
	function := false
	if macro {
		m, known := q.inherited(f, key, at.Line)
		if !known || !m.defined {
			return empty, true
		}
		function = m.parameter != ""
	}
	if !q.activeSite(f, key, off, macro, function) || q.steps < 0 {
		return empty, true
	}
	// The selected text already contains the known profile. Reapplying
	// initial flags here could override a later definition from a header.
	view := New(idx.roots...)
	if err := view.Update(owner.uri, pp.active); err != nil {
		return empty, false
	}
	h := view.files[protocol.FilePath(owner.uri)]
	target, found := h.exports[key]
	if !found || target.module != "" {
		// A previously unique type can now be unresolved. The original
		// value from the build flags is no longer a safe fallback.
		return empty, owner.exports[key].module == ""
	}
	loc := protocol.Location{URI: h.uri, Range: target.span}
	if macro {
		if !h.cppMacroAt(target.span.Start) {
			return empty, true
		}
		return loc, true
	}
	if !f.validCPPCall(r.span.Start, h, target.span.Start) {
		return empty, true
	}
	for _, other := range headers {
		if other != owner {
			view.files[protocol.FilePath(other.uri)] = other
		}
	}
	view.native, view.compilations, view.manifestKnown = idx.native, idx.compilations, idx.manifestKnown
	selected := func(path string) []byte {
		if path == protocol.FilePath(owner.uri) {
			return pp.active
		}
		return read(path)
	}
	if hits := view.Definition(f.uri, at); len(hits) == 1 && hits[0] == loc && view.cppAcceptCall(ctx, f, r, loc, selected) {
		return loc, true
	}
	return empty, false
}
