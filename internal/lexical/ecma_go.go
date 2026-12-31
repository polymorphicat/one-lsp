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
func (e *ecmaBuilder) Declare(id tsbridge.Token, kind int, export string) {
	span := e.token(id)
	e.declareBinding(e.current, id.Text, span, binding{span: span})
	if e.current == e.top {
		e.outline = append(e.outline, symbol{strings.Clone(id.Text), kind, span})
		if export != "" {
			e.exports[strings.Clone(export)] = binding{name: id.Text}
		}
	}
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

func (e *ecmaBuilder) Import(id, original tsbridge.Token, spec, name string) {
	if name == "" {
		name = commonDefault
	}
	t := binding{module: strings.Clone(spec), name: strings.Clone(name)}
	span := e.token(id)
	e.declareBinding(e.current, id.Text, span, t)
	e.refs = append(e.refs, ref{span, t})
	if original.Text != "" {
		e.refs = append(e.refs, ref{e.token(original), t})
	}
}

func (e *ecmaBuilder) Export(id, original tsbridge.Token, spec, name string) {
	t := binding{module: strings.Clone(spec), name: strings.Clone(name)}
	e.exports[strings.Clone(id.Text)] = t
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
	case "", "*", commonDefault, "default":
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
