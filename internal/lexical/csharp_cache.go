package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (c *csFile) size() uint64 {
	n := footprint.Size[csFile]() + footprint.Entries(c.types) + footprint.Slice(c.methods) + footprint.Entries(c.locals) + footprint.Slice(c.literals)
	n += uint64(len(c.namespace)) + footprint.Strings(c.statics) + footprint.Slice(c.values) + footprint.Entries(c.paths) + footprint.Entries(c.sites)
	for _, v := range c.values {
		n += uint64(len(v.owner) + len(v.name) + len(v.typ))
	}
	for _, p := range c.paths {
		n += uint64(len(p.typ)+len(p.scope)) + footprint.Slice(p.steps)
		for _, step := range p.steps {
			n += uint64(len(step.name))
		}
	}
	for key, t := range c.types {
		n += uint64(len(key)) + footprint.Strings(t.bases)
	}
	for _, m := range c.methods {
		n += uint64(len(m.owner)+len(m.name)+len(m.result)+len(m.modes)+len(m.qualification)) + footprint.Strings(m.parameters) + footprint.Strings(m.names) + footprint.Slice(m.parameterSpans)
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
	e.Strings(c.statics)
	e.Count(len(c.types))
	for name, t := range c.types {
		e.Text(name)
		e.Bool(t.contract)
		e.Bool(t.abstract)
		e.Bool(t.partial)
		e.Bool(t.restricted)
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
		e.Int(m.generic)
		e.Bool(m.requiresTypeArgs)
		e.Text(m.modes)
		e.Bool(m.explicit)
		e.Text(m.qualification)
		e.Bool(m.virtual)
		e.Bool(m.override)
		e.Bool(m.abstract)
		e.Bool(m.dispatchable)
		e.Bool(m.internal)
		e.Bool(m.public)
		e.Bool(m.static)
		e.Bool(m.extension)
		e.Bool(m.unsupported)
		e.Count(len(m.parameterSpans))
		for _, span := range m.parameterSpans {
			e.Range(span)
		}
	}
	e.Count(len(c.values))
	for _, v := range c.values {
		e.Text(v.owner)
		e.Text(v.name)
		e.Text(v.typ)
		e.Int(v.kind)
		e.Bool(v.static)
		e.Bool(v.public)
		e.Bool(v.internal)
	}
	e.Count(len(c.paths))
	for end, p := range c.paths {
		e.Uint(uint64(end.Line))
		e.Uint(uint64(end.Character))
		e.Text(p.typ)
		e.Text(p.scope)
		e.Bool(p.static)
		e.Count(len(p.steps))
		for _, step := range p.steps {
			e.Text(step.name)
			e.Uint(uint64(step.at.Line))
			e.Uint(uint64(step.at.Character))
			e.Bool(step.call)
		}
	}
	e.Count(len(c.sites))
	for at, s := range c.sites {
		e.Uint(uint64(at.Line))
		e.Uint(uint64(at.Character))
		e.Text(s.scope)
		e.Uint(uint64(s.receiver.Line))
		e.Uint(uint64(s.receiver.Character))
		e.Int(s.first)
		e.Int(s.argc)
		e.Int(s.generic)
		e.Bool(s.member)
		e.Bool(s.call)
		e.Bool(s.static)
	}
	c.literals.save(e)
}

func restoreCSharp(d *indexcache.Decoder) *csFile {
	c := &csFile{namespace: d.Text(), statics: d.Strings(), types: make(map[string]csType), locals: make(map[protocol.Range]string)}
	for range d.Count(6) {
		name := d.Text()
		c.types[name] = csType{contract: d.Bool(), abstract: d.Bool(), partial: d.Bool(), restricted: d.Bool(), bases: d.Strings()}
	}
	for range d.Count(5) {
		span := d.Range()
		c.locals[span] = d.Text()
	}
	for range d.Count(25) {
		m := csMethod{
			owner: d.Text(), name: d.Text(), result: d.Text(), callSignature: restoreCallSignature(d), span: d.Range(),
			generic: d.Int(), requiresTypeArgs: d.Bool(), modes: d.Text(),
			explicit: d.Bool(), qualification: d.Text(), virtual: d.Bool(), override: d.Bool(), abstract: d.Bool(), dispatchable: d.Bool(),
			internal: d.Bool(), public: d.Bool(), static: d.Bool(),
			extension: d.Bool(), unsupported: d.Bool(),
		}
		for range d.Count(4) {
			m.parameterSpans = append(m.parameterSpans, d.Range())
		}
		c.methods = append(c.methods, m)
	}
	for range d.Count(7) {
		c.values = append(c.values, csValue{owner: d.Text(), name: d.Text(), typ: d.Text(), kind: d.Int(), static: d.Bool(), public: d.Bool(), internal: d.Bool()})
	}
	c.paths = make(map[protocol.Position]csPath)
	for range d.Count(6) {
		end := protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}
		p := csPath{typ: d.Text(), scope: d.Text(), static: d.Bool()}
		for range d.Count(4) {
			p.steps = append(p.steps, csStep{name: d.Text(), at: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}, call: d.Bool()})
		}
		c.paths[end] = p
	}
	c.sites = make(map[protocol.Position]csSite)
	for range d.Count(11) {
		at := protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}
		c.sites[at] = csSite{
			scope: d.Text(), receiver: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())},
			first: d.Int(), argc: d.Int(), generic: d.Int(), member: d.Bool(), call: d.Bool(), static: d.Bool(),
		}
	}
	c.literals = restoreLiterals(d)
	return c
}
