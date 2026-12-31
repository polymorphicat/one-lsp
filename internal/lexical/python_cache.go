package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func (p *pyFile) size() uint64 {
	n := footprint.Size[pyFile]() + footprint.Entries(p.signatures) + footprint.Entries(p.locals) + footprint.Slice(p.literals)
	n += footprint.Slice(p.conflicts)
	for _, c := range p.conflicts {
		n += uint64(len(c.annotation) + len(c.got))
	}
	n += footprint.Entries(p.classes) + footprint.Entries(p.returns)
	for _, typ := range p.returns {
		n += uint64(len(typ.module) + len(typ.name))
	}
	for _, class := range p.classes {
		n += uint64(len(class.name)) + footprint.Slice(class.bases) + footprint.Slice(class.members)
		for _, base := range class.bases {
			n += uint64(len(base.module) + len(base.name))
		}
		for _, m := range class.members {
			n += uint64(len(m.name) + len(m.typ.module) + len(m.typ.name))
		}
	}
	for _, sig := range p.signatures {
		n += uint64(len(sig.class)) + footprint.Slice(sig.params)
		for _, arg := range sig.params {
			n += uint64(len(arg.name) + len(arg.annotation))
		}
	}
	for _, l := range p.locals {
		n += uint64(len(l.owner.module)+len(l.owner.name)) + footprint.Slice(l.narrowed)
	}
	for _, a := range p.literals {
		n += uint64(len(a.keyword) + len(a.kind))
	}
	return n
}

func (p *pyFile) save(e *indexcache.Encoder, write func(binding)) {
	e.Count(len(p.classes))
	for id, class := range p.classes {
		e.Range(id)
		e.Text(class.name)
		e.Count(len(class.bases))
		for _, base := range class.bases {
			write(base)
		}
		e.Count(len(class.members))
		for _, m := range class.members {
			e.Text(m.name)
			e.Int(m.kind)
			write(m.typ)
		}
	}
	e.Count(len(p.returns))
	for id, typ := range p.returns {
		e.Range(id)
		write(typ)
	}
	e.Count(len(p.signatures))
	for id, sig := range p.signatures {
		e.Range(id)
		e.Text(sig.class)
		e.Bool(sig.closed)
		e.Count(len(sig.params))
		for _, arg := range sig.params {
			e.Text(arg.name)
			e.Text(arg.annotation)
			e.Int(int(arg.kinds))
			e.Range(arg.span)
		}
	}
	e.Count(len(p.locals))
	for id, v := range p.locals {
		e.Range(id)
		write(v.owner)
		e.Bool(v.optional)
		e.Count(len(v.narrowed))
		for _, span := range v.narrowed {
			e.Range(span)
		}
	}
	e.Count(len(p.conflicts))
	for _, c := range p.conflicts {
		e.Range(c.span)
		e.Text(c.annotation)
		e.Text(c.got)
		e.Bool(c.returned)
	}
	e.Count(len(p.literals))
	for _, a := range p.literals {
		e.Range(a.callee)
		e.Range(a.span)
		e.Int(a.index)
		e.Text(a.keyword)
		e.Text(a.kind)
	}
}

func restorePython(d *indexcache.Decoder, read func() binding) *pyFile {
	p := newPythonFile()
	for range d.Count(7) {
		id := d.Range()
		class := pyClass{name: d.Text()}
		for range d.Count(6) {
			class.bases = append(class.bases, read())
		}
		for range d.Count(8) {
			class.members = append(class.members, pyMember{d.Text(), d.Int(), read()})
		}
		p.classes[id] = class
	}
	for range d.Count(10) {
		id := d.Range()
		p.returns[id] = read()
	}
	for range d.Count(7) {
		id := d.Range()
		sig := pySignature{class: d.Text(), closed: d.Bool()}
		for range d.Count(7) {
			sig.params = append(sig.params, pyParam{name: d.Text(), pyHint: pyHint{annotation: d.Text(), kinds: pyKinds(d.Int())}, span: d.Range()})
		}
		p.signatures[id] = sig
	}
	for range d.Count(12) {
		id := d.Range()
		local := pyLocal{owner: read(), optional: d.Bool()}
		for range d.Count(4) {
			local.narrowed = append(local.narrowed, d.Range())
		}
		p.locals[id] = local
	}
	for range d.Count(7) {
		p.conflicts = append(p.conflicts, pyConflict{span: d.Range(), annotation: d.Text(), got: d.Text(), returned: d.Bool()})
	}
	for range d.Count(11) {
		p.literals = append(p.literals, pyLiteral{d.Range(), d.Range(), d.Int(), d.Text(), d.Text()})
	}
	return p
}
