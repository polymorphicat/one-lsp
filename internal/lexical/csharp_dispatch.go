package lexical

import (
	"context"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// An implicit implementation needs both an explicit base relationship and a
// matching public instance signature. Same-spelled unrelated methods are not
// part of the group. Keep incomplete links for navigation but not for edits.
func (idx *Index) csDispatch(ctx context.Context, def protocol.Location) ([]protocol.Location, bool) {
	first := idx.files[protocol.FilePath(def.URI)]
	target := first.csMethodAt(def.Range)
	group := []protocol.Location{def}
	if target == nil || target.static || target.unsupported || !target.public {
		return group, false
	}
	related := idx.RelatedFiles(protocol.FilePath(def.URI))
	edges := map[protocol.Location][]protocol.Location{}
	unsafe := map[protocol.Location]bool{}
	for path, f := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return nil, false
		}
		if f.cs == nil || !related(path) {
			continue
		}
		for owner, t := range f.cs.types {
			if len(t.bases) == 0 {
				continue
			}
			member := idx.lookup(f, owner+"."+target.name)
			m := idx.files[protocol.FilePath(member.URI)].csMethodAt(member.Range)
			for _, base := range t.bases {
				key, contract := idx.csOwner(f, base)
				if key == "" || !contract.contract {
					unsafe[member] = true
					continue
				}
				decl := idx.lookup(f, key+"."+target.name)
				if t.contract {
					unsafe[member] = true
					unsafe[decl] = true
					continue
				}
				if decl.URI == "" {
					if len(idx.qualified[key+"."+target.name]) > 0 {
						unsafe[member] = true
					}
					continue
				}
				iface := idx.files[protocol.FilePath(decl.URI)].csMethodAt(decl.Range)
				if m == nil || iface == nil || m.static || iface.static || m.unsupported || iface.unsupported || !m.public || !iface.public ||
					m.result != iface.result || !slices.Equal(m.parameters, iface.parameters) {
					unsafe[decl] = true
					unsafe[member] = true
					continue
				}
				edges[decl] = append(edges[decl], member)
				edges[member] = append(edges[member], decl)
			}
		}
	}
	seen := map[protocol.Location]bool{def: true}
	safe := true
	for i := 0; i < len(group); i++ {
		loc := group[i]
		safe = safe && !unsafe[loc]
		for _, other := range edges[loc] {
			if !seen[other] {
				seen[other] = true
				group = append(group, other)
			}
		}
	}
	return group, safe
}

func (idx *Index) CSharpImplementations(ctx context.Context, uri string, at protocol.Position) []protocol.Location {
	out := []protocol.Location{}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 {
		return out
	}
	group, _ := idx.csDispatch(ctx, defs[0])
	for _, loc := range group {
		f := idx.files[protocol.FilePath(loc.URI)]
		m := f.csMethodAt(loc.Range)
		if m != nil && !f.cs.types[m.owner].contract && loc != defs[0] {
			out = append(out, loc)
		}
	}
	slices.SortFunc(out, func(a, b protocol.Location) int {
		if n := strings.Compare(a.URI, b.URI); n != 0 {
			return n
		}
		return protocol.Compare(a.Range.Start, b.Range.Start)
	})
	return out
}

// Refuse to emit a partial rename if the receiver of even one plausible
// call cannot be determined. Unlinked declarations retain the original
// conservative policy unless an instance use can be verified.
func (idx *Index) csRenameGroup(ctx context.Context, def protocol.Location) ([]protocol.Location, bool) {
	first := idx.files[protocol.FilePath(def.URI)]
	m := first.csMethodAt(def.Range)
	if m == nil {
		return nil, false
	}
	group, safe := idx.csDispatch(ctx, def)
	if !safe {
		return nil, false
	}
	related := idx.RelatedFiles(protocol.FilePath(def.URI))
	used := false
	for path, f := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return nil, false
		}
		if !related(path) {
			continue
		}
		if f.partial {
			return nil, false
		}
		for _, r := range f.refs {
			if r.target.module != qualified || lookupName("csharp", r.target.name) != m.name {
				continue
			}
			loc := idx.resolve(f, r)
			if loc.URI == "" {
				return nil, false
			}
			used = used || slices.Contains(group, loc)
		}
	}
	return group, len(group) > 1 || used && !first.cs.types[m.owner].contract
}
