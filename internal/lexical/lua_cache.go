package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func (f *luaFile) size() uint64 {
	n := footprint.Size[luaFile]() + footprint.Entries(f.types) + footprint.Entries(f.exported) + footprint.Entries(f.bases) + footprint.Entries(f.methods) + footprint.Entries(f.branches)
	for _, t := range f.types {
		n += uint64(len(t.module) + len(t.name))
	}
	for key, t := range f.exported {
		n += uint64(len(key) + len(t.module) + len(t.name))
	}
	for _, t := range f.bases {
		n += uint64(len(t.module) + len(t.name))
	}
	for _, m := range f.methods {
		n += uint64(len(m.name))
	}
	return n
}

func (f *luaFile) save(e *indexcache.Encoder, write func(binding)) {
	e.Count(len(f.types))
	for span, t := range f.types {
		e.Range(span)
		write(t)
	}
	e.Count(len(f.exported))
	for name, t := range f.exported {
		e.Text(name)
		write(t)
	}
	e.Count(len(f.bases))
	for owner, base := range f.bases {
		e.Range(owner)
		write(base)
	}
	e.Count(len(f.methods))
	for span, m := range f.methods {
		e.Range(span)
		e.Range(m.owner)
		e.Text(m.name)
	}
	e.Count(len(f.branches))
	for span, b := range f.branches {
		e.Range(span)
		e.Range(b.other)
		e.Range(b.then)
		e.Range(b.otherwise)
		e.Bool(b.public)
	}
}

func restoreLua(d *indexcache.Decoder, read func() binding) *luaFile {
	f := newLuaFile()
	for range d.Count(10) {
		f.types[d.Range()] = read()
	}
	for range d.Count(7) {
		f.exported[d.Text()] = read()
	}
	for range d.Count(10) {
		f.bases[d.Range()] = read()
	}
	for range d.Count(9) {
		f.methods[d.Range()] = luaMethod{owner: d.Range(), name: d.Text()}
	}
	for range d.Count(17) {
		f.branches[d.Range()] = luaBranch{other: d.Range(), then: d.Range(), otherwise: d.Range(), public: d.Bool()}
	}
	return f
}
