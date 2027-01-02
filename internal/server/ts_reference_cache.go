package server

import (
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Bound both the number of cursors and the total retained cost. Revalidate
// every graph input on each hit. These caches own no programs or source text.
const (
	tsQueryHistory         = 16
	tsReferenceCacheBudget = 2 << 20
)

type tsQuerySnapshot struct {
	target tsbridge.Site
	config string
	inputs map[string][sha256.Size]byte
	size   int
	active string
	at     tsbridge.Position
}

func newTSQuerySnapshot(target tsbridge.Site, config, active string, at tsbridge.Position) *tsQuerySnapshot {
	// Compiler paths can be slices of a larger input. Own every string kept
	// beyond this request and charge it to the same cache budget.
	target.Path = strings.Clone(target.Path)
	return &tsQuerySnapshot{
		target: target, config: strings.Clone(config),
		active: strings.Clone(active), at: at, inputs: make(map[string][sha256.Size]byte),
		size: len(target.Path) + len(config) + len(active) + 160,
	}
}

type tsReferenceCache struct {
	*tsQuerySnapshot
	cursorOnly bool
	project    *tsProjectRevision
	older      *tsReferenceCache
	include    bool
	sites      []tsbridge.Site
	primary    []tsbridge.Site
}

func newTSReferenceCache(target tsbridge.Site, config, active string, q tsbridge.MemberQuery) *tsReferenceCache {
	return &tsReferenceCache{
		tsQuerySnapshot: newTSQuerySnapshot(target, config, active, q.At),
		include:         q.IncludeDeclaration,
	}
}

func (c *tsReferenceCache) valid(v *typeView, in *tsInput, target tsbridge.Site, include bool) bool {
	if c == nil || c.target != target || c.include != include {
		return false
	}
	if c.project == nil && v.projectReader != nil && len(c.inputs) >= tsCallerReadBatch {
		return c.validCallerInputs(v, in)
	}
	return c.validInputs(v, in) && (c.project == nil || v.currentTSProject(in, c.project) != nil)
}

// Bounded live answers depend on every source in the caller scan. Check
// the same scoped bytes with the same private readers as the initial scan.
// Do not service another frame while traversing the reference cache.
func (c *tsReferenceCache) validCallerInputs(v *typeView, in *tsInput) bool {
	if c.config != in.config {
		return false
	}
	var readers tsReadGroup
	type source struct {
		input  tsProjectInput
		digest [sha256.Size]byte
	}
	batch := make([]source, 0, tsCallerReadBatch)
	verify := func() bool {
		return readers.run(in.ctx, len(batch), v.projectReader, func(i int, read tsProjectReader) bool {
			src := &batch[i]
			data := read(&src.input, false)
			return data != nil && sha256.Sum256(data) == src.digest
		})
	}
	for name, digest := range c.inputs {
		if in.ctx.Err() != nil {
			return false
		}
		if text, ok := in.loaded[name]; ok {
			if sha256.Sum256([]byte(text)) != digest {
				return false
			}
			continue
		}
		if !in.files.Contains(name) {
			return false
		}
		batch = append(batch, source{tsProjectInput{name: name, path: filepath.FromSlash(name)}, digest})
		if len(batch) == cap(batch) {
			if !verify() {
				return false
			}
			batch = batch[:0]
		}
	}
	return verify()
}

// The primary graph belongs to the exact caller and cursor. Supplemental
// batches can also be reused after a fresh query verifies the same target.
func (v *typeView) cachedTSReferences(match func(*tsReferenceCache) bool) *tsReferenceCache {
	var previous *tsReferenceCache
	for entry := v.manifest.tsReferences; entry != nil; entry = entry.older {
		if !match(entry) {
			previous = entry
			continue
		}
		if previous != nil {
			previous.older = entry.older
			entry.older = v.manifest.tsReferences
			v.manifest.tsReferences = entry
		}
		return entry
	}
	return nil
}

func (m *manifest) storeTSReferences(fresh *tsReferenceCache) {
	remaining := tsReferenceCacheBudget - fresh.size
	if remaining < 0 {
		return
	}
	tail := fresh
	count := 1
	for older := m.tsReferences; older != nil && count < tsQueryHistory; older = older.older {
		if older.size > remaining || older.target == fresh.target ||
			(fresh.active != "" && older.active == fresh.active && older.at == fresh.at) {
			continue
		}
		tail.older = older
		tail = older
		remaining -= older.size
		count++
	}
	tail.older = nil
	m.tsReferences = fresh
}

// Rechecking a large workspace graph must not allocate another copy of
// every file. Keep one scratch buffer for this request only. Check the
// submitted version and the actual bytes, including same-size disk edits.
// Snapshots use their version-bound reader instead.
func (s *session) checkScriptInput(read func(string) ([]byte, error)) func(string, [sha256.Size]byte) bool {
	return func(path string, digest [sha256.Size]byte) bool {
		config := tsConfig(path)
		if !config {
			if _, ok := s.inputGrammar(path); !ok {
				return false
			}
		}
		uri := fileURI(path)
		if d, open := s.open[uri]; open {
			return sha256.Sum256([]byte(d.Text)) == digest
		}
		if key, indexed := s.seen[uri]; (indexed || config) && key != fileKeyDigest(path, digest) {
			return false
		}
		data, err := read(path)
		return err == nil && sha256.Sum256(data) == digest
	}
}

func (v *typeView) matchesScriptInput(path string, digest [sha256.Size]byte) bool {
	if v.checkDigest != nil {
		return v.checkDigest(path, digest)
	}
	src := v.read(path)
	return src != nil && sha256.Sum256(src) == digest
}

func (c *tsQuerySnapshot) validInputs(v *typeView, in *tsInput) bool {
	if c.config != in.config {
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
		if !in.files.Contains(name) || !v.matchesScriptInput(filepath.FromSlash(name), digest) {
			return false
		}
	}
	return in.ctx.Err() == nil
}

func (c *tsQuerySnapshot) remember(graph *tsInput) bool {
	if graph.oversized {
		return false
	}
	for name, text := range graph.loaded {
		if graph.ctx.Err() != nil || !c.rememberDigest(name, sha256.Sum256([]byte(text))) {
			return false
		}
	}
	return true
}

func (c *tsQuerySnapshot) rememberDigest(name string, digest [sha256.Size]byte) bool {
	if known, ok := c.inputs[name]; ok {
		return known == digest
	}
	c.size += len(name) + 64
	if c.size > tsReferenceCacheBudget {
		return false
	}
	c.inputs[strings.Clone(name)] = digest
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
