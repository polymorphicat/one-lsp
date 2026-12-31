package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func (z *zigFile) size() uint64 {
	n := footprint.Size[zigFile]() + footprint.Entries(z.decls) + footprint.Slice([]literalArgument(z.literals))
	for key, d := range z.decls {
		n += uint64(len(key)+len(d.value)) + footprint.Size[zigDecl]() + footprint.Strings(d.params)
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
		e.Strings(d.params)
	}
	z.literals.save(e)
}

func restoreZig(d *indexcache.Decoder) *zigFile {
	count := d.Count(9)
	z := &zigFile{decls: make(map[string]*zigDecl, count)}
	for range count {
		key := d.Text()
		z.decls[key] = &zigDecl{span: d.Range(), kind: d.Int(), public: d.Bool(), value: d.Text(), params: d.Strings()}
	}
	z.literals = restoreLiterals(d)
	return z
}
