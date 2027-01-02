package lexical

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// CPPResult is shared by workspace and snapshot readers. An unresolved
// overload is a handled empty result, not permission to pick the last one.
type CPPResult struct {
	Locations []protocol.Location
	Resolved  bool
	Hover     *protocol.Hover
}

// Navigation can prove a single member but cannot prove the complete
// set of field uses, overrides or separate out-of-line definitions.
func cppMemberDeclaration(src []byte, offset int, knownCField bool) bool {
	member := false
	syntax.AtNode(src, Grammar("unit.cpp"), offset, func(id *ts.Node) {
		if id.Kind() == "field_identifier" && !knownCField {
			member = true
			return
		}
		name := nativeQualifiedName(id)
		if name.Parent() != nil && name.Parent().Kind() == "function_declarator" {
			member = id.Kind() == "field_identifier" || name.Id() != id.Id()
		}
	})
	return member
}

func (f *file) exportedCField(span protocol.Range) string {
	if f.c != nil {
		for _, s := range f.outline {
			if s.kind == 8 && s.span == span && f.exports[s.name] == (binding{span: span}) {
				return lookupName("c", s.name)
			}
		}
	}
	return ""
}

// An #undef after the use can remove a macro from the final exports.
func (f *file) macroBefore(name string, line uint32) bool {
	return slices.ContainsFunc(f.outline, func(s symbol) bool {
		return s.kind == 14 && s.name == name && s.span.Start.Line < line
	})
}

// A shared .h can contain unrelated recovery errors. An active C field
// still identifies itself when its own declaration parses cleanly. Unknown
// branches have no indexed self-reference and cannot reach this check.
func (idx nativeLookup) intactCField(ctx context.Context, f *file, span protocol.Range, read func(string) []byte) bool {
	name := f.exportedCField(span)
	if name == "" {
		return false
	}
	// A macro can rewrite a bare field token despite its owner-qualified export.
	if flags := idx.flagsFor(protocol.FilePath(f.uri)); flags != nil {
		if m := flags.macros[name]; m.defined || m.unknown {
			return false
		}
	}
	if f.macroBefore(name, span.Start.Line) {
		return false
	}
	visible := f.visibleImports(span.Start)
	headers := idx.headersThrough(f, visible)
	if !idx.headersLoaded(ctx, headers, visible) || slices.ContainsFunc(headers[1:], func(h *file) bool {
		return h.declaresMacro(name)
	}) {
		return false
	}
	src := read(protocol.FilePath(f.uri))
	if len(src) > 4<<20 {
		return false
	}
	off, ok := protocol.Offset(string(src), span.Start)
	if !ok {
		return false
	}
	var valid bool
	syntax.AtNode(src, Grammar("unit.c"), off, func(id *ts.Node) {
		decl := id.Parent()
		valid = id.Kind() == "field_identifier" && int(id.StartByte()) == off && id.Utf8Text(src) == name &&
			decl != nil && decl.Kind() == "field_declaration" && !decl.HasError()
	})
	return valid
}

func (idx *Index) CPPMember(path string, at protocol.Position) bool {
	if !cppSource(path) {
		return false
	}
	f := idx.files[path]
	_, ok := f.refAt(at)
	return f != nil && !ok
}

// Load candidate declarations before the first query. A wrapper can
// overload a header template, and a recovered declarator can itself be a
// macro invocation whose configuration comes from a different header.
func (idx *Index) CPPNeedsImports(path string, at protocol.Position) bool {
	if idx.CPPMember(path, at) {
		return true
	}
	f := idx.files[path]
	if f == nil || f.lang != "cpp" && (f.c == nil || !f.partial) {
		return false
	}
	r, ok := f.refAt(at)
	if !ok {
		return false
	}
	if f.lang != "cpp" {
		return cppSource(path) && f.visibleImports(at) > 0 && f.exportedCField(r.span) != ""
	}
	if r.target.module == included {
		for _, h := range (nativeLookup{Index: idx}).headersThrough(f, f.visibleImports(at))[1:] {
			if h.declaresMacro(r.target.name) || h.featureType(r.target.name) {
				return true
			}
		}
		return false
	}
	if r.target.module != "" {
		return false
	}
	if r.span == r.target.span {
		return f.partial || f.visibleImports(at) > 0 && f.cppBody(path, r)
	}
	a, call := f.arity(r.span.Start)
	return call && a.template && idx.cppOverload(f, at)
}

// A bare name with several declarations needs the exact argument types.
// Ordinary single-declaration jumps stay on the existing index.
func (idx *Index) cppOverload(f *file, at protocol.Position) bool {
	r, ok := f.refAt(at)
	if !ok {
		return false
	}
	switch r.target.module {
	case included:
		use := f.nativeUse(r)
		headers := (nativeLookup{Index: idx}).headersThrough(f, use.visible)
		for key := range use.names() {
			found := false
			for _, h := range headers[1:] {
				if t, ok := h.exports[key]; ok {
					if t.module == ambiguous {
						return true
					}
					found = true
				}
			}
			if found {
				break
			}
		}
	case "":
		for _, sym := range f.outline {
			if sym.kind == 12 && sym.span == r.target.span && f.exports[sym.name].module == ambiguous {
				return true
			}
		}
	}
	return false
}

func (idx *Index) CPPNeedsCallers(path string, at protocol.Position) bool {
	f := idx.files[path]
	if !cppSource(path) || f == nil {
		return false
	}
	if idx.cppOverload(f, at) {
		return true
	}
	r, ok := f.refAt(at)
	if !ok {
		return true
	}
	// C++ member declarations aren't exported as free functions.
	if r.target.module == "" && r.span == r.target.span {
		return !slices.ContainsFunc(f.outline, func(s symbol) bool { return s.span == r.span })
	}
	return false
}

// CPPBodySearch asks a lazy manifest for a bounded kind of dependency.
// A failed or cancelled search cannot prove uniqueness.
type CPPBodySearch func(path, name string, kind CPPDependency) bool

type CPPDependency uint8

const (
	CPPFunctionBodies CPPDependency = iota
	CPPDerivedClasses
	CPPArgumentHeaders
)

// Resolve a call against visible declarations before searching for a
// separate definition or derived classes. Unopened implementations must
// not participate in overload resolution or change edit identity.
func (idx *Index) CPPQuery(ctx context.Context, uri string, at protocol.Position, method string, include bool, read func(string) []byte, bodies ...CPPBodySearch) (CPPResult, bool) {
	f := idx.files[protocol.FilePath(uri)]
	var load CPPBodySearch
	if len(bodies) != 0 {
		load = bodies[0]
	}
	if method == "textDocument/implementation" && f != nil && cppSource(protocol.FilePath(uri)) {
		return idx.cppImplementations(ctx, uri, at, read, load), true
	}
	if f == nil || f.lang != "cpp" || method != "textDocument/definition" && method != "textDocument/declaration" {
		return idx.cppVisibleQuery(ctx, uri, at, method, include, read)
	}
	r, found := f.refAt(at)
	_, called := f.arity(r.span.Start)
	if !found || r.target.module != included || !called {
		result, handled := idx.cppVisibleQuery(ctx, uri, at, method, include, read)
		if !found && method == "textDocument/definition" && handled && len(result.Locations) == 1 && result.Locations[0].URI != uri {
			use := ref{span: protocol.Range{Start: at}}
			result.Locations[0] = idx.cppCallTarget(ctx, f, use, result.Locations[0], true, read, load)
		}
		return result, handled
	}
	result, handled := idx.cppVisibleQuery(ctx, uri, at, "textDocument/definition", include, read)
	if !handled || len(result.Locations) != 1 {
		return result, handled
	}
	loc := idx.cppCallTarget(ctx, f, r, result.Locations[0], method == "textDocument/definition", read, load)
	if loc.URI == "" {
		return CPPResult{Locations: []protocol.Location{}}, true
	}
	result.Locations[0] = loc
	return result, true
}

func (idx *Index) cppVisibleQuery(ctx context.Context, uri string, at protocol.Position, method string, include bool, read func(string) []byte) (CPPResult, bool) {
	path := protocol.FilePath(uri)
	out := CPPResult{Locations: []protocol.Location{}}
	f := idx.files[path]
	if !cppSource(path) || f == nil {
		return out, false
	}
	if ctx != nil && ctx.Err() != nil {
		return out, true
	}
	declaration := method == "textDocument/declaration"
	if declaration {
		// A member call and a declaration request share overload resolution.
		// Only a definition may continue from that member to a separate body.
		method = "textDocument/definition"
	}
	if method == "textDocument/definition" && f.lang == "cpp" {
		if loc, handled := idx.cppFeatureDefinition(ctx, f, at, read); handled {
			if loc.URI != "" {
				out.Resolved = true
				out.Locations = append(out.Locations, loc)
			}
			return out, true
		}
	}
	if method == "textDocument/definition" {
		if r, ok := f.refAt(at); ok && f.cppBody(path, r) {
			if loc := idx.cppPrototype(ctx, f, r.span.Start, read); loc.URI != "" {
				out.Locations = append(out.Locations, loc)
				out.Resolved = true
			}
			return out, true
		}
	}
	switch method {
	case "textDocument/definition", "textDocument/references", "textDocument/hover":
	default:
		return out, false
	}
	overloaded := idx.cppOverload(f, at)
	if method == "textDocument/definition" && f.lang == "cpp" {
		if r, ok := f.refAt(at); ok && r.target.module == included {
			if result, handled := idx.cppIncludedCall(ctx, f, r, at, read, overloaded); handled {
				return result, true
			}
		}
	}
	direct := func() (CPPResult, bool) {
		if overloaded {
			if method == "textDocument/definition" {
				r, _ := f.refAt(at)
				if loc := idx.cppRedeclaration(ctx, f, r, read); loc.URI != "" {
					return CPPResult{Resolved: true, Locations: []protocol.Location{loc}}, true
				}
			}
			return out, true
		}
		if method != "textDocument/definition" || f.lang != "cpp" || !idx.CPPMember(path, at) {
			return out, false
		}
		if loc := idx.cppDirectMember(ctx, f, at, read); loc.URI != "" {
			out.Resolved = true
			out.Locations = append(out.Locations, loc)
		}
		return out, true
	}
	if f.partial {
		// Recovery can make a trailing annotation macro look like the
		// declarator itself. Never report that use as its own definition.
		if r, ok := f.refAt(at); ok && method == "textDocument/definition" && r.target.module == "" && r.span == r.target.span {
			if (nativeLookup{Index: idx}).intactCField(ctx, f, r.span, read) {
				out.Resolved = true
				out.Locations = append(out.Locations, protocol.Location{URI: uri, Range: r.span})
			}
			return out, true
		}
		return direct()
	}
	switch method {
	case "textDocument/definition":
		if !overloaded && !idx.CPPMember(path, at) {
			if declaration {
				out.Locations = idx.Definition(uri, at)
				out.Resolved = len(out.Locations) == 1
				return out, true
			}
			return out, false
		}
	case "textDocument/references":
		if !idx.CPPNeedsCallers(path, at) {
			return out, false
		}
	}
	v := newCPPView(ctx, idx, read)
	defer v.close()
	s := v.scope(f)
	if v.incomplete {
		return direct()
	}
	fn, span, hover := s.at(at)
	if method == "textDocument/hover" && hover != "" && (fn == nil || overloaded || fn.owner != "" || fn.parameter != "") {
		out.Hover = &protocol.Hover{Contents: hover, Range: span}
		return out, true
	}
	if fn == nil || !overloaded && fn.owner == "" {
		return direct()
	}
	out.Resolved = true
	switch method {
	case "textDocument/definition":
		loc := fn.loc
		if !declaration {
			loc = v.definitionLocation(fn)
		}
		if loc.URI != "" {
			out.Locations = append(out.Locations, loc)
		} else {
			out.Resolved = false
		}
	case "textDocument/references":
		out.Locations = v.related(fn, include, "")
	}
	if v.incomplete {
		return CPPResult{Locations: []protocol.Location{}}, true
	}
	return out, true
}

// The index exports qualified out-of-line bodies, but a class name
// alone cannot invoke an instance method. Bare calls can instead have
// an implicit object in an out-of-line member definition.
func (idx *Index) cppIncludedCall(ctx context.Context, f *file, r ref, at protocol.Position, read func(string) []byte, overloaded bool) (CPPResult, bool) {
	qualified := strings.Contains(r.target.name, "::")
	arity, call := f.arity(r.span.Start)
	if !qualified && !call {
		return CPPResult{}, false
	}
	if !qualified && arity.method {
		return idx.cppImplicitCall(ctx, f, r, at, arity, read, overloaded)
	}
	if !qualified && overloaded {
		return CPPResult{}, false
	}
	knownClass := qualified && idx.cppClassQualifier(f, r)
	if !knownClass {
		if hit := idx.Definition(f.uri, at); len(hit) > 0 {
			if !idx.cppAcceptCall(ctx, f, r, hit[0], read) {
				return CPPResult{Locations: []protocol.Location{}}, true
			}
			return CPPResult{Resolved: true, Locations: hit}, true
		}
	}
	if loc := idx.cppDirectMember(ctx, f, at, read); loc.URI != "" {
		return CPPResult{Resolved: true, Locations: []protocol.Location{loc}}, true
	}
	return CPPResult{Locations: []protocol.Location{}}, knownClass
}

// Macros expand before class lookup. Only an unshadowed namespace
// function may be considered after checking the member candidates.
func (idx *Index) cppImplicitCall(ctx context.Context, f *file, r ref, at protocol.Position, arity cppArity, read func(string) []byte, overloaded bool) (CPPResult, bool) {
	out := CPPResult{Locations: []protocol.Location{}}
	hit := (nativeLookup{Index: idx}).nativeDefinitions(f, f.nativeUse(r))
	var target *file
	if len(hit) == 1 {
		target = idx.files[protocol.FilePath(hit[0].URI)]
		if target.cppMacroAt(hit[0].Range.Start) {
			return CPPResult{Resolved: true, Locations: hit}, true
		}
	}
	if loc, hidden := idx.cppMemberChoice(ctx, f, at, read, hit); hidden {
		if loc.URI != "" {
			out.Resolved = true
			out.Locations = append(out.Locations, loc)
		}
		return out, true
	}
	if overloaded {
		return out, false
	}
	if target != nil && arity.matches(target, hit[0].Range.Start) && idx.cppAcceptCall(ctx, f, r, hit[0], read) {
		out.Resolved, out.Locations = true, hit
	}
	return out, true
}

func (v *cppView) related(target *cppFunction, include bool, next string) []protocol.Location {
	return v.relatedUnits(target.loc, include, func(f *file) []protocol.Location {
		s := v.scope(f)
		if v.incomplete {
			return nil
		}
		hits, safe := s.callers(target, next)
		if next != "" && !safe {
			v.incomplete = true
		}
		return hits
	})
}

// Only a translation unit that reaches this declaration can refer to it.
// A same-named declaration from an unrelated header must remain independent.
func (v *cppView) relatedUnits(target protocol.Location, include bool, visit func(*file) []protocol.Location) []protocol.Location {
	path := protocol.FilePath(target.URI)
	dst := v.files[path]
	related := v.RelatedFiles(path)
	out := []protocol.Location{}
	if include {
		out = append(out, target)
	}
	parents := map[*file][]*file{}
	budget := 65536
	for path, f := range v.files {
		if !related(path) {
			continue
		}
		budget -= 1 + len(f.imports)
		if budget < 0 || v.ctx != nil && v.ctx.Err() != nil {
			v.incomplete = true
			return nil
		}
		for _, dep := range v.includes(f) {
			parents[dep] = append(parents[dep], f)
		}
	}
	queue := []*file{dst}
	seen := map[*file]bool{dst: true}
	for i := 0; i < len(queue); i++ {
		f := queue[i]
		for _, parent := range parents[f] {
			if !seen[parent] {
				seen[parent] = true
				queue = append(queue, parent)
			}
		}
		out = append(out, visit(f)...)
		if v.incomplete {
			return nil
		}
	}
	return sortedCPPLocations(out)
}

func sortedCPPLocations(out []protocol.Location) []protocol.Location {
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if order := strings.Compare(a.URI, b.URI); order != 0 {
			return order
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return slices.Compact(out)
}

func (s cppScope) callers(target *cppFunction, next string) ([]protocol.Location, bool) {
	u := s.local
	var out []protocol.Location
	safe := true
	// Count only proven declarations and direct calls. Function pointers,
	// dependent calls and unexpanded macro text cannot be edited safely.
	accounted := 0
	for _, fn := range u.funcs[target.name] {
		accounted++
		if fn != target && fn.owner == target.owner && slices.Equal(fn.types, target.types) {
			safe = false
		}
	}
	for _, m := range u.macros {
		if m.target == target.name {
			accounted++
		}
	}
	for _, n := range u.calls {
		c := s.call(n, 0)
		if c.name != target.name || c.owner != target.owner {
			continue
		}
		fn, _ := s.resolve(c)
		if fn == nil {
			safe = false
			continue
		}
		if c.expansion == "" {
			accounted++
		}
		if fn == target {
			if c.expansion != "" {
				safe = false
			}
			out = append(out, protocol.Location{URI: u.uri, Range: u.span(c.id)})
		}
	}
	if next != "" {
		if len(next) > 256 || len(target.name) > 256 || cppIdentifier.FindString(next) != next || cppIdentifier.FindString(target.name) != target.name {
			return nil, false
		}
		word := func(name string) *regexp.Regexp { return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`) }
		if word(next).Match(u.src) || len(word(target.name).FindAllIndex(u.src, accounted+1)) != accounted {
			safe = false
		}
	}
	return out, safe
}

func (idx *Index) cppRename(ctx context.Context, f *file, at protocol.Position, next string, read func(string) (string, error)) (string, protocol.Range, []protocol.Location, error) {
	fail := func() (string, protocol.Range, []protocol.Location, error) {
		return "", protocol.Range{}, nil, errors.New("cannot verify C++ overload and all callers")
	}
	v := newCPPView(ctx, idx, func(path string) []byte {
		text, err := read(protocol.FileURI(path))
		if err != nil {
			return nil
		}
		return []byte(text)
	})
	defer v.close()
	s := v.scope(f)
	if v.incomplete {
		return fail()
	}
	fn, span, _ := s.at(at)
	if fn == nil || fn.owner != "" || fn.parameter != "" || len(s.functions("", fn.name)) < 2 {
		return fail()
	}
	if next == "" {
		return fn.name, span, nil, nil
	}
	if next == fn.name {
		return fn.name, span, []protocol.Location{{URI: f.uri, Range: span}}, nil
	}
	refs := v.related(fn, true, next)
	if v.incomplete || len(refs) < 2 {
		return fail()
	}
	plan := renamePlan{overload: true, old: fn.name, next: next, defs: []protocol.Location{fn.loc}}
	if err := plan.verifyRefs(ctx, idx, read, refs); err != nil {
		return "", protocol.Range{}, nil, err
	}
	return fn.name, span, plan.sites, nil
}
