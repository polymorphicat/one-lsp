package lexical

import (
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func backgroundCommand(n *ts.Node) bool {
	switch n.Kind() {
	case "command", "variable_assignment", "list", "redirected_statement", "compound_statement", "function_definition":
	default:
		return false
	}
	next := n.NextSibling()
	return next != nil && next.Kind() == "&"
}

func (b *shellScan) read(id *ts.Node, s *scope, name string) {
	if id == nil || id.IsMissing() {
		return
	}
	span := b.span(id)
	b.uses = append(b.uses, use{span: span, scope: s, name: name})
	target, ok := s.lookup(name)
	if ok && (target.module == "" || target.module == ambiguous) && !strings.HasPrefix(name, "$") && b.exports[name] == target &&
		protocol.Compare(target.span.Start, b.source.Start) < 0 {
		// A later sourced file may have replaced this function. Decide
		// against the current project revision, not the scan-time index.
		target = binding{module: included, name: name, span: b.source}
	} else if !ok {
		// Include the source site in the reference cache key. Two uses of
		// the same name can see different files even on the same line.
		target = binding{module: included, name: name, span: b.source}
		if b.inFunction {
			b.forward = append(b.forward, len(b.refs))
		} else if b.source == (protocol.Range{}) {
			return
		}
	}
	b.refs = append(b.refs, ref{span, target})
}

func (b *shellScan) unset(n *ts.Node, s *scope, disabled bool) {
	prefix := "$"
	for i := uint(0); i < n.NamedChildCount(); i++ {
		child := n.NamedChild(i)
		switch child.Kind() {
		case "word":
			if strings.HasPrefix(b.text(child), "-") && strings.Contains(b.text(child), "f") {
				prefix = ""
			}
		case "variable_name":
			key := prefix + b.text(child)
			b.read(child, s, key)
			// Removing an entry outright would expose a stale parent or
			// imported binding to a subsequent use.
			s.put(key, binding{module: ambiguous, span: b.span(child)})
			if s == b.top {
				if prefix == "" {
					// A sourced unset must mask an earlier script's function.
					b.exports[key] = binding{module: ambiguous, span: b.span(child)}
				} else {
					delete(b.exports, key)
				}
			}
		default:
			b.walk(child, s, false, disabled)
		}
	}
}

// No path is resolved for a computed source. It may replace a previously
// sourced function, so an older file cannot be assumed to own a later call.
const shellUnknownSource = "\x00shell:dynamic"

func (b *shellScan) addSource(n *ts.Node) {
	arg := n.ChildByFieldName("argument")
	if arg == nil {
		return
	}
	spec := b.sourcePath(n, arg)
	if spec == "" {
		spec = shellUnknownSource
	}
	b.file.imports = append(b.file.imports, spec)
	b.reference(arg, binding{module: spec, span: b.region})
	b.source = b.span(arg)
}

// A source reference carries the span of its enclosing execution region.
// Only unconditional file-level directives survive a transitive include.
// Both spans are file-relative, so this works unchanged after cache restore.
func (f *file) visibleShellSources(at protocol.Position, direct bool) []string {
	return f.shellSourcesAfter(at, direct, protocol.Position{})
}

func (f *file) shellSourcesAfter(at protocol.Position, direct bool, after protocol.Position) []string {
	if len(f.imports) == 0 {
		return nil
	}
	var paths []string
	remaining := len(f.imports)
	for _, r := range f.refs {
		t := r.target
		if t.name != "" || t.module == "" || t.module == ambiguous {
			continue
		}
		global := t.span == (protocol.Range{})
		visible := global
		if direct {
			visible = protocol.Compare(r.span.Start, at) <= 0 && (global || t.span.Contains(at))
		}
		if visible && protocol.Compare(r.span.Start, after) >= 0 {
			if t.module == shellUnknownSource {
				paths = paths[:0]
			}
			paths = append(paths, t.module)
		}
		remaining--
		if remaining == 0 {
			break
		}
	}
	return paths
}

// Complete in the command or variable namespace of the cursor. Hide names
// invalidated by unset. Only a known effective function wins a conflict.
func (idx *Index) suggestShell(f *file, u use, items *suggestions) {
	variable := strings.HasPrefix(u.name, "$")
	kind := 3
	if variable {
		kind = 6
	}
	matches := func(key string) bool {
		return strings.HasPrefix(key, "$") == variable && strings.HasPrefix(strings.TrimPrefix(key, "$"), items.prefix)
	}
	origins := map[string]string{}
	for s := u.scope; s != nil; s = s.parent {
		for name, t := range s.names {
			if _, ok := origins[name]; ok || !matches(name) {
				continue
			}
			if protocol.Compare(t.span.Start, u.span.Start) > 0 && (s == u.scope || s.parent != nil) {
				continue
			}
			origins[name] = "local"
			if t.module == ambiguous {
				origins[name] = ""
			}
		}
	}
	for dep := range idx.includesAt(f, u.span.Start) {
		for name, t := range dep.exports {
			origin, exists := origins[name]
			if origin == "local" || !matches(name) {
				continue
			}
			if !variable && (exists || t.module == ambiguous) {
				origins[name] = idx.sourcedFunction(f, name, u.span.Start).URI
			} else if exists || t.module == ambiguous {
				origins[name] = ""
			} else {
				origins[name] = dep.uri
			}
		}
	}
	for name, origin := range origins {
		if origin != "" {
			items.add(strings.TrimPrefix(name, "$"), origin, kind)
		}
	}
}
