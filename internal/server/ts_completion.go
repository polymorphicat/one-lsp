package server

import (
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Keep a bounded history for undo and revisiting recent positions in a
// single open buffer. Discovery and removal invalidate all entries because
// either may change module resolution.
// Re-read every dependency through the same version checks on reuse, even
// when no watcher notification was delivered. Never retain compiler objects.
const (
	tsCompletionBudget = 64 << 10
	tsCompletionLimit  = 4
)

type tsCompletion struct {
	older   *tsCompletion
	cost    int
	name    string
	offset  int
	configs []string
	inputs  map[string][sha256.Size]byte
	items   []tsbridge.Candidate
	extend  bool
	growth  int
}

// Validate the previous graph before materializing a new compiler manifest.
func (c *tsCompletion) matches(v *typeView, name string, offset int, text string, js bool) bool {
	if c == nil || c.name != name || offset < c.offset || offset > len(text) || v.ctx != nil && v.ctx.Err() != nil {
		return false
	}
	var sum [sha256.Size]byte
	if offset > c.offset {
		// Hash the exact old document with only the inserted identifier
		// characters removed. Both sides of the cursor must still match.
		if !c.extend || offset-c.offset > c.growth || js != (sourceLanguage(name) == "javascript") {
			return false
		}
		if !tsbridge.IsIdentifierExtension(text[c.offset:offset]) {
			return false
		}
		h := sha256.New()
		h.Write([]byte(text[:c.offset]))
		h.Write([]byte(text[offset:]))
		h.Sum(sum[:0])
	} else {
		sum = sha256.Sum256([]byte(text))
	}
	if sum != c.inputs[name] {
		return false
	}
	active := filepath.FromSlash(name)
	root := containingRoot(v.roots, active)
	if root == "" || !slices.Equal(c.configs, v.tsConfigs(root, active, js)) {
		return false
	}
	for path, digest := range c.inputs {
		if path == name {
			continue
		}
		dep := filepath.FromSlash(path)
		if v.ctx != nil && v.ctx.Err() != nil || containingRoot(v.roots, dep) != root {
			return false
		}
		if !v.manifest.known(dep) && !(tsConfig(dep) && v.hasConfig(dep)) {
			return false
		}
		data := v.read(dep)
		if data == nil || sha256.Sum256(data) != digest {
			return false
		}
	}
	return v.ctx == nil || v.ctx.Err() == nil
}

// Stable partition from the compiler's original order on every extension.
// Re-ranking a previously ranked list would reorder the fuzzy alternatives.
func (c *tsCompletion) ranked(prefix string) []tsbridge.Candidate {
	if !c.extend {
		return c.items
	}
	items := make([]tsbridge.Candidate, 0, len(c.items))
	for _, matching := range []bool{true, false} {
		for _, item := range c.items {
			if strings.HasPrefix(item.Label, prefix) == matching {
				items = append(items, item)
			}
		}
	}
	return items
}

func rememberTSCompletion(in *tsInput, name string, offset int, result tsbridge.MemberResult) *tsCompletion {
	items := result.Items
	if result.MemberOrder != nil {
		items = result.MemberOrder
	}
	growth := tsInputLimit
	budget := tsCompletionBudget - len(name)
	for _, item := range items {
		budget -= len(item.Label) + 24 // string header and kind on 64-bit hosts
	}
	for _, config := range in.configs {
		budget -= len(config)
	}
	digests := make(map[string][sha256.Size]byte, len(in.loaded))
	for path, text := range in.loaded {
		growth -= len(text)
		budget -= len(path) + sha256.Size + 16
		if budget < 0 {
			return nil
		}
		digests[strings.Clone(path)] = sha256.Sum256([]byte(text))
	}
	return &tsCompletion{
		cost: tsCompletionBudget - budget,
		name: name, offset: offset, configs: in.configs, inputs: digests,
		items: items, extend: result.MemberOrder != nil, growth: growth,
	}
}

// Promote a hit without keeping duplicate links. A matching buffer still
// needs fresh reads of all dependencies, including unsaved overlays.
func (m *manifest) recentCompletion(v *typeView, name string, offset int, text string, js bool) *tsCompletion {
	var previous *tsCompletion
	for c := m.lastTS; c != nil; c = c.older {
		if !c.matches(v, name, offset, text, js) {
			previous = c
			continue
		}
		if previous != nil {
			previous.older = c.older
			c.older = m.lastTS
			m.lastTS = c
		}
		return c
	}
	return nil
}

func (m *manifest) storeCompletion(c *tsCompletion, open bool) {
	previous := m.lastTS
	m.lastTS = c
	if !open || c == nil {
		return
	}
	remaining := tsCompletionBudget - c.cost
	tail := c
	for count := 1; previous != nil && count < tsCompletionLimit; previous = previous.older {
		if previous.name != c.name || previous.cost > remaining {
			break
		}
		// A changed dependency can produce a new answer at the same cursor.
		if previous.offset == c.offset && previous.inputs[c.name] == c.inputs[c.name] {
			continue
		}
		tail.older = previous
		tail = previous
		remaining -= previous.cost
		count++
	}
	tail.older = nil
}

// Each ordered session owns at most one hot editor state.
type tsEditor struct {
	definitions [tsQueryHistory]*tsQuerySnapshot
	root        string
	roots       []string
	configs     []string
	files       *tsbridge.FileSet
	cache       tsbridge.CompletionCache
}

func (m *manifest) closeTSEditor(path string) {
	if m != nil && (tsConfig(path) || sourceLanguage(path) == "typescript" || sourceLanguage(path) == "javascript") {
		m.releaseTSProject()
		m.tsEditor = nil
		m.lastTS = nil
	}
}

func (e *tsEditor) matches(root string, roots, configs []string) bool {
	return e != nil && root == e.root && slices.Equal(e.roots, roots) && slices.Equal(e.configs, configs)
}
