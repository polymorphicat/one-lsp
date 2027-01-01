package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (p *pyFile) size() uint64 {
	n := footprint.Size[pyFile]() + footprint.Entries(p.signatures) + footprint.Entries(p.locals) + footprint.Slice(p.literals)
	n += footprint.Entries(p.paths) + footprint.Slice(p.stars)
	for _, star := range p.stars {
		n += uint64(len(star.module))
	}
	if list := p.all; list != nil {
		n += footprint.Size[pyExports]() + footprint.Entries(list.names) + footprint.Slice(list.sources)
		for name := range list.names {
			n += uint64(len(name))
		}
		for _, src := range list.sources {
			n += uint64(len(src.module) + len(src.name))
		}
	}
	pathSize := func(path pyPath) uint64 {
		return uint64(len(path.root.module)+len(path.root.name)) + footprint.Strings(path.steps)
	}
	for _, path := range p.paths {
		n += pathSize(path)
	}
	n += footprint.Entries(p.choices)
	for _, paths := range p.choices {
		n += footprint.Slice(paths)
		for _, path := range paths {
			n += pathSize(path)
		}
	}
	n += footprint.Slice(p.localBindings)
	n += footprint.Entries(p.reaching)
	for _, spans := range p.reaching {
		n += footprint.Slice(spans)
	}
	n += footprint.Entries(p.primary)
	for _, primary := range p.primary {
		n += uint64(len(primary.module) + len(primary.name))
	}
	n += footprint.Entries(p.unions)
	for _, arms := range p.unions {
		n += footprint.Slice(arms)
		for _, arm := range arms {
			n += uint64(len(arm.module) + len(arm.name))
		}
	}
	n += footprint.Slice(p.conflicts)
	for _, c := range p.conflicts {
		n += uint64(len(c.annotation) + len(c.got))
	}
	n += footprint.Entries(p.classes) + footprint.Entries(p.returns)
	for _, typ := range p.returns {
		n += uint64(len(typ.module) + len(typ.name))
	}
	for _, class := range p.classes {
		n += uint64(len(class.name)) + footprint.Slice(class.bases)
		for _, base := range class.bases {
			n += uint64(len(base.module) + len(base.name))
		}
		for _, members := range [][]pyMember{class.members, class.setup, class.nested} {
			n += footprint.Slice(members)
			for _, m := range members {
				n += uint64(len(m.name) + len(m.typ.module) + len(m.typ.name))
			}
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
	e.Count(len(p.stars))
	for _, star := range p.stars {
		e.Text(star.module)
		e.Uint(uint64(star.at.Line))
		e.Uint(uint64(star.at.Character))
	}
	e.Bool(p.all != nil)
	if list := p.all; list != nil {
		e.Bool(list.names != nil)
		e.Count(len(list.names))
		for name := range list.names {
			e.Text(name)
		}
		e.Count(len(list.sources))
		for _, src := range list.sources {
			write(src)
		}
	}
	e.Count(len(p.paths))
	for span, path := range p.paths {
		e.Range(span)
		write(path.root)
		e.Strings(path.steps)
	}
	e.Count(len(p.choices))
	for span, paths := range p.choices {
		e.Range(span)
		e.Count(len(paths))
		for _, path := range paths {
			write(path.root)
			e.Strings(path.steps)
		}
	}
	e.Count(len(p.unions))
	for span, arms := range p.unions {
		e.Range(span)
		e.Count(len(arms))
		for _, t := range arms {
			write(t)
		}
	}
	e.Count(len(p.localBindings))
	for _, span := range p.localBindings {
		e.Range(span)
	}
	e.Count(len(p.reaching))
	for at, spans := range p.reaching {
		e.Range(at)
		e.Count(len(spans))
		for _, span := range spans {
			e.Range(span)
		}
	}
	e.Count(len(p.primary))
	for current, earlier := range p.primary {
		e.Range(current)
		write(earlier)
	}
	e.Count(len(p.classes))
	for id, class := range p.classes {
		e.Range(id)
		e.Text(class.name)
		e.Count(len(class.bases))
		for _, base := range class.bases {
			write(base)
		}
		for _, members := range [][]pyMember{class.members, class.setup, class.nested} {
			e.Count(len(members))
			for _, m := range members {
				e.Text(m.name)
				e.Int(m.kind)
				write(m.typ)
				e.Range(m.span)
				e.Int(int(m.receiver))
			}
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
		e.Bool(v.self)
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
	for range d.Count(3) {
		p.stars = append(p.stars, pyStar{module: d.Text(), at: protocol.Position{Line: uint32(d.Uint()), Character: uint32(d.Uint())}})
	}
	if d.Bool() {
		p.all = &pyExports{}
		if d.Bool() {
			p.all.names = make(map[string]bool)
		}
		for range d.Count(1) {
			name := d.Text()
			if p.all.names != nil {
				p.all.names[name] = true
			}
		}
		for range d.Count(6) {
			p.all.sources = append(p.all.sources, read())
		}
	}
	for range d.Count(11) {
		if p.paths == nil {
			p.paths = make(map[protocol.Range]pyPath)
		}
		span := d.Range()
		p.paths[span] = pyPath{root: read(), steps: d.Strings()}
	}
	for range d.Count(5) {
		if p.choices == nil {
			p.choices = make(map[protocol.Range][]pyPath)
		}
		span := d.Range()
		for range d.Count(7) {
			p.choices[span] = append(p.choices[span], pyPath{root: read(), steps: d.Strings()})
		}
	}
	for range d.Count(5) {
		if p.unions == nil {
			p.unions = make(map[protocol.Range][]binding)
		}
		id := d.Range()
		for range d.Count(6) {
			p.unions[id] = append(p.unions[id], read())
		}
	}
	for range d.Count(4) {
		p.localBindings = append(p.localBindings, d.Range())
	}
	for range d.Count(5) {
		if p.reaching == nil {
			p.reaching = make(map[protocol.Range][]protocol.Range)
		}
		at := d.Range()
		var spans []protocol.Range
		for range d.Count(4) {
			spans = append(spans, d.Range())
		}
		p.reaching[at] = spans
	}
	for range d.Count(10) {
		if p.primary == nil {
			p.primary = make(map[protocol.Range]binding)
		}
		current := d.Range()
		p.primary[current] = read()
	}
	for range d.Count(9) {
		id := d.Range()
		class := pyClass{name: d.Text()}
		for range d.Count(6) {
			class.bases = append(class.bases, read())
		}
		for _, members := range []*[]pyMember{&class.members, &class.setup, &class.nested} {
			for range d.Count(12) {
				*members = append(*members, pyMember{name: d.Text(), kind: d.Int(), typ: read(), span: d.Range(), receiver: pyReceiver(d.Int())})
			}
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
		local := pyLocal{owner: read(), optional: d.Bool(), self: d.Bool()}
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
