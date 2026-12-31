package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (c *csFile) size() uint64 {
	n := footprint.Size[csFile]() + footprint.Entries(c.types) + footprint.Slice(c.methods) + footprint.Entries(c.locals) + footprint.Slice(c.literals)
	n += uint64(len(c.namespace)) + footprint.Slice(c.values) + footprint.Entries(c.paths)
	for _, v := range c.values {
		n += uint64(len(v.owner) + len(v.name) + len(v.typ))
	}
	for _, p := range c.paths {
		n += uint64(len(p.typ)+len(p.scope)) + footprint.Strings(p.steps)
	}
	for key, t := range c.types {
		n += uint64(len(key)) + footprint.Strings(t.bases)
	}
	for _, m := range c.methods {
		n += uint64(len(m.owner)+len(m.name)+len(m.result)) + footprint.Strings(m.parameters) + footprint.Strings(m.names)
	}
	for _, v := range c.locals {
		n += uint64(len(v))
	}
	for _, l := range c.literals {
		n += uint64(len(l.kind) + len(l.name))
	}
	return n
}

func (c *csFile) save(e *indexcache.Encoder) {
	e.Text(c.namespace)
	e.Count(len(c.types))
	for name, t := range c.types {
		e.Text(name)
		e.Bool(t.contract)
		e.Strings(t.bases)
	}
	e.Count(len(c.locals))
	for span, typ := range c.locals {
		e.Range(span)
		e.Text(typ)
	}
	e.Count(len(c.methods))
	for _, m := range c.methods {
		e.Text(m.owner)
		e.Text(m.name)
		e.Text(m.result)
		m.callSignature.save(e)
		e.Range(m.span)
		e.Bool(m.public)
		e.Bool(m.static)
		e.Bool(m.extension)
		e.Bool(m.unsupported)
	}
	e.Count(len(c.values))
	for _, v := range c.values {
		e.Text(v.owner)
		e.Text(v.name)
		e.Text(v.typ)
		e.Int(v.kind)
		e.Bool(v.static)
		e.Bool(v.public)
	}
	e.Count(len(c.paths))
	for end, p := range c.paths {
		e.Uint(uint64(end.Line))
		e.Uint(uint64(end.Character))
		e.Text(p.typ)
		e.Text(p.scope)
		e.Bool(p.static)
		e.Strings(p.steps)
	}
	c.literals.save(e)
}

func restoreCSharp(d *indexcache.Decoder) *csFile {
	c := &csFile{namespace: d.Text(), types: make(map[string]csType), locals: make(map[protocol.Range]string)}
	for range d.Count(3) {
		name := d.Text()
		c.types[name] = csType{contract: d.Bool(), bases: d.Strings()}
	}
	for range d.Count(5) {
		span := d.Range()
		c.locals[span] = d.Text()
	}
	for range d.Count(14) {
		c.methods = append(c.methods, csMethod{
			owner: d.Text(), name: d.Text(), result: d.Text(), callSignature: restoreCallSignature(d), span: d.Range(),
			public: d.Bool(), static: d.Bool(), extension: d.Bool(), unsupported: d.Bool(),
		})
	}
	for range d.Count(6) {
		c.values = append(c.values, csValue{owner: d.Text(), name: d.Text(), typ: d.Text(), kind: d.Int(), static: d.Bool(), public: d.Bool()})
	}
	c.paths = make(map[protocol.Position]csPath)
	for range d.Count(6) {
		end := protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}
		c.paths[end] = csPath{typ: d.Text(), scope: d.Text(), static: d.Bool(), steps: d.Strings()}
	}
	c.literals = restoreLiterals(d)
	return c
}
