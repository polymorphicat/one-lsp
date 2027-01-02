package lexical

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// Resolve only literal module names in common source directories. When a
// package has two candidate files, choosing one requires build information.
func haskellPath(root, dir, spec string, known func(string) bool) string {
	for part := range strings.SplitSeq(spec, ".") {
		if part == "" {
			return ""
		}
		for i, r := range part {
			if i == 0 && !unicode.IsUpper(r) || !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '\'' {
				return ""
			}
		}
	}
	path := strings.ReplaceAll(spec, ".", "/") + ".hs"
	match := ""
	for _, base := range []string{root, filepath.Join(root, "src"), dir} {
		candidate := filepath.Join(base, path)
		if candidate != match && known(candidate) {
			if match != "" {
				return ""
			}
			match = candidate
		}
	}
	return match
}

type haskellImports struct {
	scope
	rules     []haskellImport
	qualifier binding
}

const haskellWildcard = "\x00recordWildcard"

type haskellImport struct {
	module string
	names  map[string]bool
	hiding bool
}

// An open import supplies a possible spelling, never a global search. Retain
// one provider only if all matching rules name the same module. Resolution
// still requires the supplier to export the symbol from that exact module.
func (m *haskellImports) bind(name string) {
	if _, known := m.names[name]; known {
		return
	}
	var supplier string
	for _, rule := range m.rules {
		if rule.names != nil && rule.names[name] == rule.hiding {
			continue
		}
		if rule.module == ambiguous || supplier != "" && supplier != rule.module {
			m.put(name, binding{module: ambiguous})
			return
		}
		supplier = rule.module
	}
	if supplier != "" {
		m.put(name, binding{module: supplier, name: supplier + "." + name})
	}
}

func (h *haskellScan) addImport(n *ts.Node) {
	mod := n.ChildByFieldName("module")
	if mod == nil || n.HasError() {
		return
	}
	spec := h.text(mod)
	rule := haskellImport{module: spec, hiding: haskellChild(n, "hiding") != nil}
	// A package-qualified import can compete for the same spelling, but
	// its module cannot be identified from a workspace path alone.
	if n.ChildByFieldName("package") != nil {
		rule.module = ambiguous
	} else if !slices.Contains(h.file.imports, spec) {
		h.module(nil, spec)
	}
	target := binding{module: rule.module, name: spec + "."}
	if rule.module != ambiguous {
		h.reference(mod, target)
	}
	if names := n.ChildByFieldName("names"); names != nil {
		rule.names = make(map[string]bool)
		for item := range haskellChildren(names) {
			if id := item.ChildByFieldName("variable"); id != nil {
				name := h.text(id)
				rule.names[name] = true
				if rule.module != ambiguous {
					h.reference(id, binding{module: spec, name: spec + "." + name})
				}
			}
		}
	}
	owner := spec
	if alias := n.ChildByFieldName("alias"); alias != nil {
		owner = h.text(alias)
		target = binding{span: h.span(alias)}
		h.reference(alias, target)
	}
	add := func(key string) {
		m := h.from[key]
		if m == nil {
			m = &haskellImports{qualifier: target}
			h.from[key] = m
		} else if m.qualifier != target {
			m.qualifier = binding{module: ambiguous}
		}
		m.rules = append(m.rules, rule)
	}
	add(owner)
	if haskellChild(n, "qualified") == nil {
		add("")
	}
}

func (h *haskellScan) read(id *ts.Node, s *scope, owner string) {
	if h.pyCursor != nil && !h.completionAt(id) {
		return
	}
	name := h.text(id)
	if owner != "" && owner == h.home {
		if h.pyCursor != nil {
			h.use(id, &scope{names: h.top.names}, name, "")
			return
		}
		if target, ok := h.top.names[name]; ok {
			h.reference(id, target)
		}
		return
	}
	m := h.from[owner]
	if owner != "" {
		if m == nil {
			return
		}
		s = &m.scope
		if m.qualifier.module != ambiguous {
			// In a qualified expression the grammar includes the final dot.
			mod := id.Parent().ChildByFieldName("module")
			if mod != nil && mod.NamedChildCount() == 1 {
				h.reference(mod.NamedChild(0), m.qualifier)
			}
		}
	}
	if owner == "" {
		for env := s; env != nil; env = env.parent {
			if _, blocked := env.names[haskellWildcard]; blocked {
				return
			}
			if _, found := env.names[name]; found {
				m = nil
				break
			}
		}
	}
	if h.pyCursor != nil {
		// An open import is a potential supplier for navigation. Never turn
		// the partial identifier itself into evidence that the name exists.
		if imports := h.from[owner]; imports != nil {
			for _, rule := range imports.rules {
				if !rule.hiding {
					for listed := range rule.names {
						imports.bind(listed)
					}
				}
			}
		}
		s = visibleNames(s)
	} else if m != nil {
		m.bind(name)
	}
	h.use(id, s, name, "")
}
