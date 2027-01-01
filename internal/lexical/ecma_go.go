package lexical

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The compiler's scanner reports UTF-8 offsets. Build line starts once per
// file and translate them to LSP columns without rescanning long source lines.
type ecmaBuilder struct {
	*builder
	current *scope
	lines   []int
	slots   []tsbridge.Token
}

// Most modules only have named bindings. Keep wildcard sources and the
// display ranges of anonymous exports off the common file representation.
type ecmaExports struct {
	stars            []string
	keys             []protocol.Range
	properties       map[string]protocol.Range
	statement, arrow protocol.Range
}

func (f *file) ecmaStars() []string {
	if f.ecma == nil {
		return nil
	}
	return f.ecma.stars
}

func (f *file) addECMAStar(spec string) {
	if f.ecma == nil {
		f.ecma = &ecmaExports{}
	}
	f.ecma.stars = append(f.ecma.stars, spec)
}

func (idx *Index) scanECMA(path string, src []byte) *builder {
	f := &file{lang: Language(path), exports: map[string]binding{}}
	b := &builder{file: f, top: &scope{}, src: src, guard: idx.guard}
	e := ecmaBuilder{builder: b, current: b.top, lines: make([]int, 1, bytes.Count(b.src, []byte{'\n'})+1)}
	for i := 0; i < len(b.src); {
		c := b.src[i]
		if c == '\n' {
			e.lines = append(e.lines, i+1)
		}
		if c < utf8.RuneSelf {
			i++
			continue
		}
		r, n := utf8.DecodeRune(b.src[i:])
		for j := utf16.RuneLen(r); j < n; j++ {
			b.extra = append(b.extra, i+j)
		}
		i += n
	}
	if !tsbridge.VisitBindings(path, string(src), &e) {
		return nil
	}
	// A transpiler can reserve an export with void 0 before its actual
	// assignment. Link that write only if the module still exports it.
	for _, slot := range e.slots {
		if target, ok := f.exports[slot.Text]; ok {
			if target.module == "" && target.name != "" {
				e.Use(slot, target.name, "")
			} else {
				e.refs = append(e.refs, ref{e.token(slot), target})
			}
		}
	}
	return b
}

func (e *ecmaBuilder) position(offset int) protocol.Position {
	line := sort.SearchInts(e.lines, offset+1) - 1
	col := offset - e.lines[line]
	if len(e.extra) != 0 {
		col -= sort.SearchInts(e.extra, offset) - sort.SearchInts(e.extra, e.lines[line])
	}
	return protocol.Position{Line: uint32(line), Character: uint32(col)}
}

func (e *ecmaBuilder) token(t tsbridge.Token) protocol.Range {
	return protocol.Range{Start: e.position(t.Start), End: e.position(t.End)}
}

func (e *ecmaBuilder) Enter() { e.current = &scope{parent: e.current} }
func (e *ecmaBuilder) Leave() { e.current = e.current.parent }

// Clone tokens that survive finish. Temporary scope keys and local uses can
// point into the source, but installed bindings must not retain the file.
func (e *ecmaBuilder) localScope(up int) *scope {
	s := e.current
	for range up {
		s = s.parent
	}
	return s
}

func (e *ecmaBuilder) Declare(id tsbridge.Token, kind int, export string, up int) {
	span := e.token(id)
	s := e.localScope(up)
	e.declareBinding(s, id.Text, span, binding{span: span})
	if s == e.top {
		e.outline = append(e.outline, symbol{strings.Clone(id.Text), kind, span})
		if export != "" {
			e.exportBinding(strings.Clone(export), binding{name: id.Text})
		}
	}
}

func (e *ecmaBuilder) OutlineMember(container string, id tsbridge.Token, kind int) {
	e.addMember(container, symbol{strings.Clone(id.Text), kind, e.token(id)})
}

// An exports.foo assignment defines a property, not a local variable foo.
// Its span is a declaration in its own right even when a local has that name.
func (e *ecmaBuilder) ExportValue(id tsbridge.Token, kind int, name string) {
	key := ecmaExportName(name)
	target := binding{span: e.token(id)}
	if e.ecma != nil {
		delete(e.ecma.properties, key)
	}
	e.exports[key] = target
	e.refs = append(e.refs, ref{target.span, target})
	e.outline = append(e.outline, symbol{strings.Clone(id.Text), kind, target.span})
}

func (e *ecmaBuilder) ClearExports() {
	clear(e.exports)
	e.slots = nil
	if e.ecma != nil {
		// Replacing module.exports does not remove the module's imports.
		e.ecma = &ecmaExports{keys: e.ecma.keys}
	}
}

func (e *ecmaBuilder) ExportSlot(id tsbridge.Token) {
	e.slots = append(e.slots, id)
}

func (e *ecmaBuilder) CommonJSProperty(id tsbridge.Token, exported bool) {
	if e.ecma == nil {
		e.ecma = &ecmaExports{}
	}
	if !exported {
		e.ecma.keys = append(e.ecma.keys, e.token(id))
		return
	}
	if e.ecma.properties == nil {
		e.ecma.properties = make(map[string]protocol.Range)
	}
	e.ecma.properties[strings.Clone(id.Text)] = e.token(id)
}

// CommonJSPropertyRange returns the export key for a matching destructuring
// key. Calls and aliases still navigate to the underlying declaration, which
// also stays the common identity used for references and rename.
func (idx *Index) CommonJSPropertyRange(path string, at protocol.Position, def protocol.Location) (protocol.Range, bool) {
	f := idx.files[path]
	if f == nil || f.ecma == nil {
		return protocol.Range{}, false
	}
	for _, key := range f.ecma.keys {
		if !key.Contains(at) {
			continue
		}
		r, ok := f.refAt(at)
		if !ok || r.target.module == "" {
			break
		}
		dest := idx.imported(f, r.target.module)
		if dest == nil || dest.uri != def.URI || dest.ecma == nil || dest.exports[r.target.name].span != def.Range {
			break
		}
		span, found := dest.ecma.properties[r.target.name]
		return span, found
	}
	return protocol.Range{}, false
}

func (e *ecmaBuilder) ExportAll(spec string) {
	e.addECMAStar(strings.Clone(spec))
}

func (e *ecmaBuilder) exportBinding(name string, target binding) {
	if prev, exists := e.exports[name]; name == "default" && exists && prev != target {
		target = binding{module: ambiguous}
	}
	e.exports[name] = target
}

// A default export without a name has a stable identity at the keyword.
// Its definition spans a statement or expression, never an editable name.
func (e *ecmaBuilder) AnonymousDefault(keyword, statement, arrow tsbridge.Token) {
	if e.ecma == nil {
		e.ecma = &ecmaExports{}
	}
	e.ecma.statement, e.ecma.arrow = e.token(statement), e.token(arrow)
	target := binding{span: e.token(keyword)}
	e.exportBinding("default", target)
	e.refs = append(e.refs, ref{target.span, target})
}

func (f *file) anonymousDefault(span protocol.Range) bool {
	return f != nil && f.ecma != nil && f.ecma.statement != (protocol.Range{}) &&
		span != (protocol.Range{}) && f.exports["default"].span == span
}

// ECMADefaultRanges returns display ranges for an anonymous export while
// keeping the keyword as the reference identity across aliases and callers.
func (idx *Index) ECMADefaultRanges(def protocol.Location) (statement, arrow protocol.Range, ok bool) {
	f := idx.files[protocol.FilePath(def.URI)]
	if !f.anonymousDefault(def.Range) {
		return statement, arrow, false
	}
	return f.ecma.statement, f.ecma.arrow, true
}

// Distinguish module.exports = value from exports.default = value.
func ecmaExportName(name string) string {
	if name == "" {
		return commonDefault
	}
	return strings.Clone(name)
}

func (e *ecmaBuilder) Use(id tsbridge.Token, name, member string) {
	if id.End > id.Start {
		e.uses = append(e.uses, use{e.token(id), e.current, name, strings.Clone(member)})
	}
}

func (e *ecmaBuilder) Module(id tsbridge.Token, spec string) {
	spec = strings.Clone(spec)
	e.file.imports = append(e.file.imports, spec)
	e.refs = append(e.refs, ref{e.token(id), binding{module: spec}})
}

func (e *ecmaBuilder) ImportedMember(id tsbridge.Token, spec string) {
	t := binding{module: strings.Clone(spec), name: strings.Clone(id.Text)}
	e.refs = append(e.refs, ref{e.token(id), t})
}

// A default ES import may use a CommonJS value. A property such as
// require("./lib").default must instead exist on the exported object.
const jsDefaultImport = "\x00jsDefaultImport"

func (e *ecmaBuilder) Import(id, original tsbridge.Token, spec, name string, up int) {
	if name == "" {
		name = commonDefault
	} else if e.lang == "javascript" && name == "default" && original.Text == "" {
		name = jsDefaultImport
	}
	t := binding{module: strings.Clone(spec), name: strings.Clone(name)}
	span := e.token(id)
	if name == "*" {
		t.span = span
	}
	e.declareBinding(e.localScope(up), id.Text, span, t)
	e.refs = append(e.refs, ref{span, t})
	if original.Text != "" {
		e.refs = append(e.refs, ref{e.token(original), t})
	}
}

// ECMANamespaceAlias returns the local name of an import * as declaration
// for display at a use. The declaration itself still opens the module.
// Keep resolution for references and rename independent of this display range.
func (idx *Index) ECMANamespaceAlias(path string, at protocol.Position) (protocol.Range, bool) {
	f := idx.files[path]
	if f == nil || f.partial || f.lang != "javascript" && f.lang != "typescript" {
		return protocol.Range{}, false
	}
	r, ok := f.refAt(at)
	if !ok || r.target.name != "*" || r.target.module == "" || r.target.span == (protocol.Range{}) || r.target.span == r.span {
		return protocol.Range{}, false
	}
	return r.target.span, true
}

func (e *ecmaBuilder) Export(id, original tsbridge.Token, spec, name string) {
	t := binding{module: strings.Clone(spec), name: strings.Clone(name)}
	e.exportBinding(ecmaExportName(id.Text), t)
	for _, x := range []tsbridge.Token{original, id} {
		if x.End <= x.Start {
			continue
		}
		if spec == "" {
			e.Use(x, name, "")
		} else {
			e.refs = append(e.refs, ref{e.token(x), t})
		}
	}
}

// ImportAlias skips the compiler for ordinary rename requests. The lexical
// index retains the exported spelling on both the import and its uses.
func (idx *Index) ImportAlias(uri, text string, at protocol.Position) bool {
	r, ok := idx.files[protocol.FilePath(uri)].refAt(at)
	if !ok || r.target.module == "" {
		return false
	}
	switch r.target.name {
	case "", "*", commonDefault, jsDefaultImport, "default":
		return false
	}
	spelling, _, ok := (&protocol.IdentifierCursor{Text: text}).Read(r.span)
	return ok && spelling != r.target.name
}

// TSFunction reports whether a target is a TypeScript function and whether
// another declaration may contribute its visible call signatures.
func (idx *Index) TSFunction(def protocol.Location) (function, overloaded bool) {
	f := idx.files[protocol.FilePath(def.URI)]
	if f == nil || f.lang != "typescript" {
		return false, false
	}
	for _, sym := range f.outline {
		if sym.span == def.Range && sym.kind == 12 {
			return true, idx.checkDeclaration(f, sym.span, sym.name) != nil
		}
	}
	return false, false
}

// TSDefinitionCheck identifies top-level bindings that can have more than
// one definition. Only the checker can confirm a merge or call signature.
func (idx *Index) TSDefinitionCheck(def protocol.Location) (merged, callable bool) {
	f := idx.files[protocol.FilePath(def.URI)]
	if f == nil || f.lang != "typescript" && f.lang != "javascript" {
		return false, false
	}
	for _, sym := range f.outline {
		if sym.span != def.Range {
			continue
		}
		if f.lang == "javascript" {
			// A new expression can select both a class and its constructor.
			return false, sym.kind == 5
		}
		switch sym.kind {
		case 11: // interface or type
			return idx.checkDeclaration(f, sym.span, sym.name) != nil, false
		case 5, 13: // class or variable
			return false, true
		}
	}
	return false, false
}
