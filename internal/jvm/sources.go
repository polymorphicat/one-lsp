package jvm

import (
	"net/url"
	"strings"
)

const sourcePrefix = "one-lsp:/sources/"

// Keep only the text and declaration ranges, not the parsed source tree.
// Signatures remain the identity for reference and call hierarchy queries.
type sourceView struct {
	uri, text string
	positions map[Range]Range // signature selection to source selection
}

func (idx *Index) definition(s *symbol) Location {
	if s.file.archive != "" {
		if doc := idx.classDocument(s.file.uri); doc != nil {
			if view := doc.attachedSource(); view != nil {
				if pos, ok := view.positions[s.selection]; ok {
					return Location{URI: view.uri, Range: pos}
				}
			}
		}
	}
	return s.location()
}

func (idx *Index) sourceDocument(uri string) (*api, *sourceView) {
	path, ok := strings.CutPrefix(uri, sourcePrefix)
	i := strings.LastIndexByte(path, '/')
	if !ok || i <= 0 {
		return nil, nil
	}
	// The filename in a client URI is never used to open a file. Rebuild
	// the expected URI from a class already in the active classpath.
	key := "one-lsp:/" + path[:i]
	if doc := idx.classDocument(key); doc != nil {
		if view := doc.attachedSource(); view != nil && view.uri == uri {
			return doc, view
		}
	}
	return nil, nil
}

func (doc *api) attachedSource() *sourceView {
	if doc.checked {
		return doc.source
	}
	if doc.filename == "" {
		return nil
	}
	uri := sourcePrefix + strings.TrimPrefix(doc.uri, "one-lsp:/") + "/" + url.PathEscape(doc.filename)
	doc.checked = doc.lib.visitSources(doc.name, doc.filename, func(data []byte) bool {
		f, err := parse(uri, data)
		if err != nil {
			return false
		}
		byPath := make(map[string][]*symbol)
		for _, s := range f.symbols {
			if !s.local && !s.private {
				byPath[s.path()] = append(byPath[s.path()], s)
			}
		}
		positions := make(map[Range]Range)
		match := func(s *symbol) {
			if decl := matchSource(s, byPath[s.path()]); decl != nil {
				positions[s.selection] = decl.selection
			}
		}
		if doc.typ != nil {
			match(doc.typ)
		}
		for name, group := range doc.members {
			for _, s := range group {
				if s.name == name {
					match(s)
				}
			}
		}
		if len(positions) == 0 {
			return false
		}
		doc.source = &sourceView{uri: uri, text: string(data), positions: positions}
		// Kotlin and Java projections share their parent class LRU entry.
		if e := doc.lib.cache[doc.name]; e != nil {
			weight := len(data) + len(uri) + 64*len(positions) + 128
			e.Value.(*api).weight += weight
			doc.lib.weight += weight
			doc.lib.trim()
		}
		return true
	})
	return doc.source
}

// Don't choose an arbitrary overload when source and bytecode disagree.
func matchSource(binary *symbol, candidates []*symbol) *symbol {
	var match *symbol
candidate:
	for _, s := range candidates {
		if binary.isType() != s.isType() || binary.callable() != s.callable() || len(binary.params) != len(s.params) ||
			(binary.maxArgs < 0) != (s.maxArgs < 0) || simpleType(binary.extension) != simpleType(s.extension) {
			continue
		}
		for i, p := range s.params {
			if p != "" && simpleType(p) != simpleType(binary.params[i]) {
				continue candidate
			}
		}
		if match != nil {
			return nil
		}
		match = s
	}
	return match
}
