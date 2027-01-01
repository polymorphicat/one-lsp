package server

import (
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Keep one declaration's checked batches. Only an identical query can also
// reuse the primary graph's sites. Revalidate all input contents on a hit.
// No source text, compiler host or program is retained.
const tsReferenceCacheBudget = 2 << 20

type tsReferenceCache struct {
	target  tsbridge.Site
	config  string
	include bool
	inputs  map[string][sha256.Size]byte
	sites   []tsbridge.Site
	size    int

	active  string
	at      tsbridge.Position
	primary []tsbridge.Site
}

func newTSReferenceCache(target tsbridge.Site, config, active string, q tsbridge.MemberQuery) *tsReferenceCache {
	// Compiler paths can be slices of a larger input. Own every string
	// kept beyond this request and charge it to the same cache budget.
	target.Path = strings.Clone(target.Path)
	return &tsReferenceCache{
		target: target, config: strings.Clone(config), include: q.IncludeDeclaration,
		active: strings.Clone(active), at: q.At, inputs: make(map[string][sha256.Size]byte),
		size: len(target.Path) + len(config) + len(active),
	}
}

func (c *tsReferenceCache) valid(v *typeView, in *tsInput, target tsbridge.Site, include bool) bool {
	if c == nil || c.target != target || c.config != in.config || c.include != include {
		return false
	}
	for name, digest := range c.inputs {
		if in.ctx.Err() != nil {
			return false
		}
		if src, ok := in.loaded[name]; ok {
			if sha256.Sum256([]byte(src)) != digest {
				return false
			}
			continue
		}
		if !in.files.Contains(name) {
			return false
		}
		src := v.read(filepath.FromSlash(name))
		if src == nil || sha256.Sum256(src) != digest {
			return false
		}
	}
	return in.ctx.Err() == nil
}

func (c *tsReferenceCache) remember(graph *tsInput) bool {
	for name, text := range graph.loaded {
		if graph.ctx.Err() != nil {
			return false
		}
		digest := sha256.Sum256([]byte(text))
		if known, ok := c.inputs[name]; ok {
			if known != digest {
				return false
			}
			continue
		}
		c.size += len(name) + 64
		if c.size > tsReferenceCacheBudget {
			return false
		}
		c.inputs[strings.Clone(name)] = digest
	}
	return true
}

func (c *tsReferenceCache) copySites(sites []tsbridge.Site) ([]tsbridge.Site, bool) {
	c.size += len(sites) * 32
	if c.size > tsReferenceCacheBudget {
		return nil, false
	}
	out := slices.Clone(sites)
	var prev string
	for i, site := range out {
		if site.Path != prev {
			c.size += len(site.Path)
			if c.size > tsReferenceCacheBudget {
				return nil, false
			}
			prev = strings.Clone(site.Path)
		}
		out[i].Path = prev
	}
	return out, true
}

func (c *tsReferenceCache) save(sites []tsbridge.Site, initial tsbridge.MemberResult) bool {
	var ok bool
	c.sites, ok = c.copySites(sites)
	if ok && initial.OmitDeclaration.Path == "" {
		c.primary, ok = c.copySites(initial.Sites)
	} else {
		// Contextual declarations change the include flag inside the bridge.
		// Recheck that selection even when the supplemental sites are valid.
		c.active = ""
	}
	return ok
}
