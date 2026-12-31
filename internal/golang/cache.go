package golang

import (
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/rpc"
)

// Only the scan result is portable. Re-evaluate build constraints and bind
// outlines to this URI. The token.FileSet and go/types objects stay local.
func (idx *Index) restore(uri, path string, c *indexcache.Cache, k indexcache.Key, digest [32]byte) (protocol.ParseState, bool) {
	s := &source{path: path, digest: digest}
	state := protocol.Parsed
	if !c.Load(indexcache.Source, k, func(d *indexcache.Decoder) {
		if d.Bool() {
			state = protocol.Partial
		}
		s.variant = variant(d.Int())
		if s.variant < production || s.variant > externalTest {
			d.Reject()
			return
		}
		for i := range s.names {
			s.names[i] = d.Uint()
		}
		s.imports = d.Strings()
		s.outline = make([]protocol.CallItem, d.Count(11))
		for i := range s.outline {
			s.outline[i] = protocol.CallItem{URI: uri, Name: d.Text(), Kind: d.Int(), Detail: d.Text(), Range: d.Range(), Selection: d.Range()}
		}
		if d.Bool() {
			s.rpc = &rpc.File{Notes: d.Notes(), Calls: make([]rpc.Site, d.Count(6))}
			for i := range s.rpc.Calls {
				s.rpc.Calls[i] = rpc.Site{Range: d.Range(), Name: d.Text(), Qualified: d.Text()}
			}
		}
	}) {
		return "", false
	}
	idx.install(s)
	return state, true
}

func (idx *Index) Save(uri string, state protocol.ParseState, c *indexcache.Cache, k indexcache.Key) {
	s := idx.files[protocol.FilePath(uri)]
	if idx.isolated || s == nil {
		return
	}
	c.Save(k, func(e *indexcache.Encoder) {
		e.Bool(state == protocol.Partial)
		e.Int(int(s.variant))
		for _, bits := range s.names {
			e.Uint(bits)
		}
		e.Strings(s.imports)
		e.Count(len(s.outline))
		for _, item := range s.outline {
			e.Text(item.Name)
			e.Int(item.Kind)
			e.Text(item.Detail)
			e.Range(item.Range)
			e.Range(item.Selection)
		}
		e.Bool(s.rpc != nil)
		if s.rpc != nil {
			e.Notes(s.rpc.Notes)
			e.Count(len(s.rpc.Calls))
			for _, site := range s.rpc.Calls {
				e.Range(site.Range)
				e.Text(site.Name)
				e.Text(site.Qualified)
			}
		}
	})
}
