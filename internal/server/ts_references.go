package server

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
)

// Only compile callers with the same effective project. The same import
// alias can resolve to a different declaration in a nested tsconfig.
func (v *typeView) sameTSProject(in *tsInput, name string) bool {
	if len(v.manifest.tsConfigNames) == 0 {
		return true
	}
	p := filepath.FromSlash(name)
	configs := v.tsConfigs(in.root, p, sourceLanguage(p) == "javascript")
	if len(configs) == 0 {
		return in.config == ""
	}
	return configs[0] == in.config
}

// Imports can reach other projects even when they were excluded as roots.
// Check once per physical file, including for the snapshot reader.
func (v *typeView) tsProjectReferences(in *tsInput, sites []tsbridge.Site) []tsbridge.Site {
	if len(v.manifest.tsConfigNames) == 0 {
		return sites
	}
	checked := map[string]bool{}
	return slices.DeleteFunc(sites, func(site tsbridge.Site) bool {
		ok, seen := checked[site.Path]
		if !seen {
			ok = v.sameTSProject(in, site.Path)
			checked[site.Path] = ok
		}
		return !ok
	})
}

// A partial graph can answer read-only queries, but must never authorize
// edits. Configuration files share the compiler's input budget with sources.
func (v *typeView) tsReverseRoots(in *tsInput, name, text string, offset int, edit bool) []string {
	roots := []string{name}
	count := 0
	for other := range in.files.Paths() {
		if in.ctx.Err() != nil {
			return nil
		}
		count++
		if count > tsFileLimit {
			if edit {
				return nil
			}
			in.large = true
			return v.nearbyTSRoots(in, name, text, offset)
		}
		if other != name && !tsConfig(other) {
			roots = append(roots, other)
		}
	}
	filtered := roots[:1]
	for _, other := range roots[1:] {
		if v.sameTSProject(in, other) {
			filtered = append(filtered, other)
		} else if edit {
			return nil
		}
	}
	slices.Sort(filtered[1:])
	return filtered
}

// Search open buffers before adjacent files. Only the current session can
// supply a new or unsaved caller, which may be in another directory.
func (v *typeView) openTSCallers(in *tsInput, name, word string) []string {
	if v.openSources == nil {
		return nil
	}
	var opened []string
	for p, src := range v.openSources {
		if in.ctx.Err() != nil {
			return nil
		}
		other := filepath.ToSlash(p)
		if other != name && in.files.Contains(other) && !tsConfig(other) && containsScriptName(src, word, strings.Index) {
			opened = append(opened, other)
		}
	}
	slices.Sort(opened)
	return opened
}

func tsWordAt(text string, offset int) string {
	start := len(strings.TrimRightFunc(text[:offset], tsIdentifierPart))
	end := len(text) - len(strings.TrimLeftFunc(text[offset:], tsIdentifierPart))
	return text[start:end]
}

func (v *typeView) nearbyTSRoots(in *tsInput, name, text string, offset int) []string {
	roots := []string{name}
	word := tsWordAt(text, offset)
	if word == "" {
		return roots
	}
	opened := v.openTSCallers(in, name, word)
	var adjacent []string
	dir := path.Dir(name)
	for other := range in.files.Paths() {
		if in.ctx.Err() != nil {
			return nil
		}
		if other == name || path.Dir(other) != dir || tsConfig(other) {
			continue
		}
		if _, ok := slices.BinarySearch(opened, other); !ok {
			adjacent = append(adjacent, other)
		}
	}
	slices.Sort(adjacent)
	// Keep one eighth of the file budget for compiler-discovered dependencies.
	// A text match only selects a source. The checker confirms each binding.
	add := func(paths []string) {
		for _, other := range paths {
			if in.ctx.Err() != nil || in.limited || len(in.loaded) >= tsFileLimit*7/8 {
				return
			}
			if !v.sameTSProject(in, other) {
				continue
			}
			if src, ok := in.read(other); ok && containsScriptName(src, word, strings.Index) {
				roots = append(roots, other)
			}
		}
	}
	add(opened)
	v.preferTSCallerImports(in, dir, roots[1:])
	add(adjacent)
	if in.ctx.Err() != nil {
		return nil
	}
	return roots
}

// Reserve direct imports of active callers before a depth-first traversal
// can exhaust the budget. A subclass may inherit the requested member from
// a sibling, so visit imports from the declaration's directory first.
func (v *typeView) preferTSCallerImports(in *tsInput, dir string, callers []string) {
	canRead := func() bool {
		return in.ctx.Err() == nil && !in.limited && len(in.loaded) < tsImportHintLimit
	}
	var later []string
	for _, caller := range callers {
		if !canRead() {
			return
		}
		for _, dep := range v.syntax.Dependencies(filepath.FromSlash(caller), v.manifest.known) {
			name := filepath.ToSlash(dep)
			if path.Dir(name) == dir {
				in.read(name)
				if !canRead() {
					return
				}
			} else if len(later) < tsImportHintLimit {
				later = append(later, name)
			}
		}
	}
	for _, name := range later {
		if !canRead() {
			return
		}
		in.read(name)
	}
}
