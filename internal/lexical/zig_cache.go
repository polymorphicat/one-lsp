package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (z *zigFile) size() uint64 {
	n := footprint.Size[zigFile]() + footprint.Entries(z.decls) + footprint.Slice([]literalArgument(z.literals))
	for key, d := range z.decls {
		n += uint64(len(key)+len(d.value)) + footprint.Size[zigDecl]()
		if d.sig != nil {
			n += footprint.Size[zigSignature]() + footprint.Strings(d.sig.params) + footprint.Strings(d.sig.types) + footprint.Strings(d.sig.tuple)
		}
	}
	n += footprint.Slice(z.locals)
	for _, hint := range z.locals {
		n += uint64(len(hint.path))
	}
	n += footprint.Slice(z.pathLists)
	for _, args := range z.pathLists {
		n += footprint.Strings(args)
	}
	for _, l := range z.literals {
		n += uint64(len(l.kind) + len(l.name))
	}
	return n
}

func (z *zigFile) save(e *indexcache.Encoder) {
	e.Count(len(z.decls))
	for key, d := range z.decls {
		e.Text(key)
		e.Range(d.span)
		e.Int(d.kind)
		e.Bool(d.public)
		e.Text(d.value)
		if d.kind == 12 {
			e.Strings(d.sig.params)
			e.Strings(d.sig.types)
			e.Strings(d.sig.tuple)
			e.Bool(d.sig.factory)
			e.Bool(d.sig.body)
		}
	}
	e.Count(len(z.locals))
	for _, hint := range z.locals {
		e.Uint(uint64(hint.at.Line))
		e.Uint(uint64(hint.at.Character))
		e.Text(hint.path)
	}
	e.Count(len(z.pathLists))
	for _, args := range z.pathLists {
		e.Strings(args)
	}
	z.literals.save(e)
}

func restoreZig(d *indexcache.Decoder) *zigFile {
	count := d.Count(9)
	z := &zigFile{decls: make(map[string]*zigDecl, count)}
	for range count {
		key := d.Text()
		decl := &zigDecl{span: d.Range(), kind: d.Int(), public: d.Bool(), value: d.Text()}
		if decl.kind == 12 {
			decl.sig = &zigSignature{params: d.Strings(), types: d.Strings(), tuple: d.Strings(), factory: d.Bool(), body: d.Bool()}
		}
		z.decls[key] = decl
	}
	z.locals = make([]zigLocal, d.Count(3))
	for i := range z.locals {
		z.locals[i] = zigLocal{at: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}, path: d.Text()}
	}
	z.pathLists = make([][]string, d.Count(1))
	for i := range z.pathLists {
		z.pathLists[i] = d.Strings()
	}
	z.literals = restoreLiterals(d)
	return z
}
