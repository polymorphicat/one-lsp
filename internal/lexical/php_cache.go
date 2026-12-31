package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (p *phpFile) size() uint64 {
	n := footprint.Size[phpFile]() + footprint.Entries(p.locals) + footprint.Entries(p.signatures) + footprint.Slice([]literalArgument(p.literals))
	n += footprint.Entries(p.types)
	for key, t := range p.types {
		n += uint64(len(key)) + footprint.Size[phpType]() + footprint.Slice(t.members) + footprint.Strings(t.bases)
		for _, m := range t.members {
			n += uint64(len(m.name) + len(m.result))
		}
	}
	for _, v := range p.locals {
		n += uint64(len(v.typ) + len(v.name))
	}
	for _, m := range p.signatures {
		n += footprint.Strings(m.parameters) + footprint.Strings(m.names)
	}
	for _, l := range p.literals {
		n += uint64(len(l.kind) + len(l.name))
	}
	return n
}

func (p *phpFile) save(e *indexcache.Encoder) {
	e.Bool(p.strict)
	e.Count(len(p.types))
	for key, t := range p.types {
		e.Text(key)
		e.Strings(t.bases)
		e.Count(len(t.members))
		for _, m := range t.members {
			e.Text(m.name)
			e.Text(m.result)
			e.Int(m.kind)
			e.Bool(m.public)
			e.Bool(m.protected)
			e.Bool(m.static)
		}
	}
	e.Count(len(p.locals))
	for span, v := range p.locals {
		e.Range(span)
		e.Text(v.typ)
		e.Text(v.name)
	}
	e.Count(len(p.signatures))
	for span, m := range p.signatures {
		e.Range(span)
		m.callSignature.save(e)
		e.Bool(m.public)
		e.Bool(m.static)
	}
	p.literals.save(e)
}

func restorePHP(d *indexcache.Decoder) *phpFile {
	p := &phpFile{strict: d.Bool()}
	if count := d.Count(3); count > 0 {
		p.types = make(map[string]*phpType, count)
		for range count {
			key := d.Text()
			t := &phpType{bases: d.Strings()}
			for range d.Count(6) {
				t.add(d.Text(), d.Text(), d.Int(), phpAccess{d.Bool(), d.Bool(), d.Bool()})
			}
			p.types[key] = t
		}
	}
	if count := d.Count(6); count > 0 {
		p.locals = make(map[protocol.Range]phpLocal, count)
		for range count {
			span := d.Range()
			p.locals[span] = phpLocal{d.Text(), d.Text()}
		}
	}
	if count := d.Count(9); count > 0 {
		p.signatures = make(map[protocol.Range]phpSignature, count)
		for range count {
			span := d.Range()
			p.signatures[span] = phpSignature{callSignature: restoreCallSignature(d), public: d.Bool(), static: d.Bool()}
		}
	}
	p.literals = restoreLiterals(d)
	return p
}
