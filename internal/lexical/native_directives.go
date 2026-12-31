package lexical

import (
	"iter"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The preprocessor follows declaration order in both C and C++. Keep only
// file-local facts here: the included files can be replaced by overlays.
type nativeDirectives struct {
	namespaces   []cppNamespace
	arities      []cppArity
	nativeEvents []nativeEvent
	includeLines []uint32
	optional     []int    // positions of includes under unknown preprocessor conditions
	pending      []string // names that cannot be safely renamed under this profile
}

func (c *nativeDirectives) size() uint64 {
	n := footprint.Size[nativeDirectives]() + footprint.Slice(c.includeLines) + footprint.Slice(c.optional) + footprint.Strings(c.pending)
	n += footprint.Slice(c.nativeEvents) + footprint.Slice(c.arities) + footprint.Slice(c.namespaces)
	for _, ns := range c.namespaces {
		n += uint64(len(ns.prefix))
	}
	for _, e := range c.nativeEvents {
		n += uint64(len(e.name) + len(e.value))
	}

	return n
}

func (c *nativeDirectives) save(e *indexcache.Encoder) {
	e.Count(len(c.namespaces))
	for _, ns := range c.namespaces {
		e.Range(ns.span)
		e.Text(ns.prefix)
	}
	e.Count(len(c.arities))
	for _, a := range c.arities {
		e.Int(int(a.at.Line))
		e.Int(int(a.at.Character))
		e.Int(int(a.min))
		e.Int(int(a.max))
		e.Uint(a.flags())
	}
	e.Strings(c.pending)
	e.Count(len(c.optional))
	for _, i := range c.optional {
		e.Int(i)
	}
	e.Count(len(c.includeLines))
	for _, line := range c.includeLines {
		e.Int(int(line))
	}
	e.Count(len(c.nativeEvents))
	for _, event := range c.nativeEvents {
		e.Int(event.line)
		e.Text(event.name)
		e.Text(event.value)
	}
}

func restoreNativeDirectives(d *indexcache.Decoder) *nativeDirectives {
	c := &nativeDirectives{}
	for range d.Count(5) {
		c.namespaces = append(c.namespaces, cppNamespace{d.Range(), d.Text()})
	}
	c.arities = make([]cppArity, d.Count(5))
	for i := range c.arities {
		a := &c.arities[i]
		a.at.Line = uint32(d.Int())
		a.at.Character = uint32(d.Int())
		a.min = uint8(d.Int())
		a.max = uint8(d.Int())
		flags := d.Uint()
		if flags > 3 {
			d.Reject()
		}
		a.template, a.method = flags&1 != 0, flags&2 != 0
	}
	c.pending = d.Strings()
	for range d.Count(1) {
		c.optional = append(c.optional, d.Int())
	}
	for range d.Count(1) {
		c.includeLines = append(c.includeLines, uint32(d.Int()))
	}
	for range d.Count(3) {
		c.nativeEvents = append(c.nativeEvents, nativeEvent{d.Int(), d.Text(), d.Text()})
	}
	return c
}

type cppNamespace struct {
	span   protocol.Range
	prefix string
}

type nativeUse struct {
	name, scope string
	visible     int
}

func (f *file) nativeUse(r ref) nativeUse {
	use := nativeUse{name: r.target.name, visible: f.visibleImports(r.span.Start)}
	if name, global := strings.CutPrefix(use.name, "::"); global {
		use.name = name
		return use
	}
	// Namespace bodies are recorded in preorder. The last enclosing one
	// is the smallest, even for nested namespaces on the same line.
	for i := len(f.namespaces) - 1; i >= 0; i-- {
		if ns := f.namespaces[i]; ns.span.Contains(r.span.Start) {
			use.scope = ns.prefix
			break
		}
	}
	return use
}

// C++ lookup starts in the nearest namespace. An explicit :: skips the
// enclosing scopes. A conflicting or uncertain match stops the search.
func (u nativeUse) names() iter.Seq[string] {
	return func(yield func(string) bool) {
		for scope := u.scope; scope != ""; {
			if !yield(scope + u.name) {
				return
			}
			n := strings.LastIndex(strings.TrimSuffix(scope, "::"), "::")
			if n < 0 {
				break
			}
			scope = scope[:n+2]
		}
		yield(u.name)
	}
}
