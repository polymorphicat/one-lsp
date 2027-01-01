package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func (f *dartFile) size() uint64 {
	n := footprint.Size[dartFile]() + footprint.Entries(f.decls) + footprint.Slice(f.edges) + footprint.Slice(f.checks)
	n += footprint.Entries(f.projections) + footprint.Entries(f.rules) + footprint.Entries(f.arguments)
	n += footprint.Entries(f.bases)
	for _, bases := range f.bases {
		n += footprint.Slice(bases.others)
		for _, b := range bases.others {
			n += uint64(len(b.name) + len(b.module))
		}
	}
	for _, inputs := range f.arguments {
		n += footprint.Slice(inputs)
		for _, in := range inputs {
			n += uint64(len(in.path.module) + len(in.path.name))
		}
	}
	for _, pr := range f.projections {
		n += uint64(len(pr.layers)+len(pr.elem.module)+len(pr.elem.name)) + footprint.Slice(pr.paths)
		for _, v := range pr.paths {
			n += uint64(len(v.module) + len(v.name))
		}
	}
	for _, e := range f.edges {
		n += uint64(len(e.spec)+len(e.prefix)) + footprint.Strings(e.show) + footprint.Strings(e.hide)
	}
	for _, decl := range f.decls {
		n += uint64(len(decl.key)+len(decl.label)+len(decl.typ.module)+len(decl.typ.name)) + footprint.Slice(decl.params)
		for _, param := range decl.params {
			n += uint64(len(param.name) + len(param.label) + len(param.typ))
		}
	}
	for _, check := range f.checks {
		n += footprint.Slice(check.args)
		for _, arg := range check.args {
			n += uint64(len(arg.name) + len(arg.got))
		}
	}
	return n
}

func (f *dartFile) save(e *indexcache.Encoder, write func(binding)) {
	e.Count(len(f.edges))
	for _, edge := range f.edges {
		e.Text(edge.spec)
		e.Text(edge.prefix)
		e.Bool(edge.export)
		e.Bool(edge.limited)
		e.Strings(edge.show)
		e.Strings(edge.hide)
	}
	e.Count(len(f.decls))
	for span, decl := range f.decls {
		e.Range(span)
		e.Text(decl.key)
		e.Text(decl.label)
		e.Int(decl.kind)
		e.Bool(decl.static)
		e.Bool(decl.getter)
		e.Bool(decl.inferredReference)
		write(decl.typ)
		e.Count(len(decl.params))
		for _, p := range decl.params {
			e.Text(p.name)
			e.Text(p.label)
			e.Text(p.typ)
			e.Bool(p.named)
			e.Bool(p.required)
			e.Range(p.span)
		}
	}
	e.Count(len(f.bases))
	for span, bases := range f.bases {
		e.Range(span)
		e.Bool(bases.alias)
		e.Count(len(bases.others))
		for _, b := range bases.others {
			write(b)
		}
	}
	e.Count(len(f.projections))
	for id, pr := range f.projections {
		e.Range(id)
		e.Text(pr.layers)
		write(pr.elem)
		e.Bool(pr.record)
		e.Count(len(pr.paths))
		for _, v := range pr.paths {
			write(v)
		}
	}
	e.Count(len(f.rules))
	for id, r := range f.rules {
		e.Range(id)
		e.Int(r.source)
		e.Int(r.guard)
		e.Bool(r.future)
		e.Bool(r.closure)
	}
	e.Count(len(f.arguments))
	for id, inputs := range f.arguments {
		e.Range(id)
		e.Count(len(inputs))
		for _, in := range inputs {
			e.Int(in.kind)
			write(in.path)
		}
	}
	e.Count(len(f.checks))
	for _, c := range f.checks {
		e.Range(c.target)
		e.Bool(c.assignment)
		e.Count(len(c.args))
		for _, arg := range c.args {
			e.Range(arg.span)
			e.Text(arg.name)
			e.Text(arg.got)
		}
	}
}

func restoreDart(d *indexcache.Decoder, read func() binding) *dartFile {
	f := &dartFile{decls: make(map[protocol.Range]dartDecl)}
	for range d.Count(6) {
		f.addEdge(dartEdge{spec: d.Text(), prefix: d.Text(), export: d.Bool(), limited: d.Bool(), show: d.Strings(), hide: d.Strings()})
	}
	for range d.Count(17) {
		span := d.Range()
		decl := dartDecl{key: d.Text(), label: d.Text(), kind: d.Int(), static: d.Bool(),
			getter: d.Bool(), inferredReference: d.Bool(), typ: read()}
		for range d.Count(9) {
			decl.params = append(decl.params, dartParam{name: d.Text(), label: d.Text(), typ: d.Text(), named: d.Bool(), required: d.Bool(), span: d.Range()})
		}
		f.decls[span] = decl
	}
	for range d.Count(6) {
		if f.bases == nil {
			f.bases = make(map[protocol.Range]dartBases)
		}
		span := d.Range()
		bases := dartBases{alias: d.Bool()}
		for range d.Count(6) {
			bases.others = append(bases.others, read())
		}
		f.bases[span] = bases
	}
	for range d.Count(11) {
		if f.projections == nil {
			f.projections = make(map[protocol.Range]dartProjection)
		}
		id := d.Range()
		p := dartProjection{layers: d.Text(), elem: read(), record: d.Bool()}
		for range d.Count(6) {
			p.paths = append(p.paths, read())
		}
		f.projections[id] = p
	}
	for range d.Count(8) {
		if f.rules == nil {
			f.rules = make(map[protocol.Range]dartRule)
		}
		id := d.Range()
		f.rules[id] = dartRule{source: d.Int(), guard: d.Int(), future: d.Bool(), closure: d.Bool()}
	}
	for range d.Count(5) {
		if f.arguments == nil {
			f.arguments = make(map[protocol.Range][]dartEvidence)
		}
		id := d.Range()
		for range d.Count(7) {
			f.arguments[id] = append(f.arguments[id], dartEvidence{kind: d.Int(), path: read()})
		}
	}
	for range d.Count(6) {
		c := dartCheck{target: d.Range(), assignment: d.Bool()}
		for range d.Count(6) {
			c.args = append(c.args, dartArg{span: d.Range(), name: d.Text(), got: d.Text()})
		}
		f.checks = append(f.checks, c)
	}
	return f
}
