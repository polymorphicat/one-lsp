package jvm

import (
	"cmp"
	"slices"
	"strings"
)

func (idx *Index) target(uri string, p Position) (*reference, []*symbol) {
	f := idx.files[uri]
	if f == nil {
		if doc, view := idx.sourceDocument(uri); view != nil {
			for sig, pos := range view.positions {
				if pos.Contains(p) {
					if s := doc.at(sig.Start); s != nil {
						return &reference{decl: s, name: s.name, span: pos}, []*symbol{s}
					}
				}
			}
			return nil, nil
		}
		if doc := idx.classDocument(uri); doc != nil {
			if s := doc.at(p); s != nil {
				return &reference{decl: s, name: s.name, span: s.selection}, []*symbol{s}
			}
		}
		return nil, nil
	}
	if site := f.importAt(p); site != nil {
		_, name := split(site.path)
		return &reference{name: name, span: site.span}, idx.importTargets(f, site)
	}
	r := f.at(p)
	return r, idx.resolve(f, r, 0)
}

func (idx *Index) Definition(uri string, p Position) []Location {
	if t, _ := idx.scriptAt(uri, p); t.loc.URI != "" {
		return []Location{t.loc}
	}
	_, targets := idx.target(uri, p)
	out := []Location{}
	for _, s := range targets {
		out = append(out, idx.definition(s))
	}
	return out
}

func (idx *Index) TypeDefinition(uri string, p Position) []Location {
	f := idx.files[uri]
	if f == nil {
		return nil
	}
	name := idx.receiver(f, f.at(p), 0)
	if name == "" {
		return nil
	}
	var out []Location
	for _, s := range idx.lookup(f, name, -1) {
		if s.isType() {
			out = append(out, idx.definition(s))
		}
	}
	return out
}
func (idx *Index) References(uri string, p Position, includeDecl bool) []Location {
	return idx.references(uri, p, includeDecl, false)
}
func (idx *Index) Highlights(uri string, p Position) []Location {
	return idx.references(uri, p, true, true)
}
func (idx *Index) references(uri string, p Position, includeDecl, local bool) []Location {
	if t, _ := idx.scriptAt(uri, p); t.loc.URI != "" {
		return idx.scriptReferences(t.loc, includeDecl)
	}
	_, targets := idx.target(uri, p)
	out := []Location{}
	if len(targets) == 0 {
		return out
	}
	names := map[string]bool{}
	for _, s := range targets {
		s.bindings(func(_, name string) { names[name] = true })
		if s.link != nil {
			names[s.link.name] = true
		}
		if includeDecl && s.file.archive != "" {
			out = append(out, idx.definition(s))
		}
	}
	candidates := idx.candidates(names, local)
	for _, f := range idx.files {
		if local && uri != f.uri {
			continue
		}
		for _, site := range f.importSites {
			_, name := split(site.path)
			if site.star || !names[name] {
				continue
			}
			for _, s := range idx.importTargets(f, &site) {
				if slices.ContainsFunc(targets, func(other *symbol) bool { return sameDeclaration(s, other) }) {
					out = append(out, Location{URI: f.uri, Range: site.name})
					break
				}
			}
		}
		for _, r := range candidates.forFile(f, names) {
			if !includeDecl && r.decl != nil {
				continue
			}
			for _, s := range idx.resolve(f, r, 0) {
				if slices.ContainsFunc(targets, func(other *symbol) bool { return sameDeclaration(s, other) }) {
					out = append(out, Location{URI: f.uri, Range: r.span})
					break
				}
			}
		}
	}
	slices.SortFunc(out, compareLocations)
	return out
}
func compareLocations(a, b Location) int {
	if a.URI != b.URI {
		return cmp.Compare(a.URI, b.URI)
	}
	return compare(a.Range.Start, b.Range.Start)
}

func (idx *Index) Hover(uri string, p Position) *Hover {
	if t, span := idx.scriptAt(uri, p); t.loc.URI != "" {
		return &Hover{Contents: t.detail, Range: span}
	}
	r, targets := idx.target(uri, p)
	if len(targets) == 0 {
		if f := idx.files[uri]; f != nil {
			if site := f.importAt(p); site != nil && !site.star {
				const help = "One LSP 暂未找到这个导入。按 F12 可尝试按需获取允许下载的公开依赖。" +
					"若依赖尚未下载，可在可信项目中执行 **One LSP: Import Maven or Gradle Build**。" +
					"公开依赖也可用 **One LSP: Sync Dependencies with Sources**。"
				return &Hover{Range: site.span, Contents: help}
			}
		}
		return nil
	}
	var parts []string
	for _, s := range targets {
		lang := "java"
		if s.file.kotlin {
			lang = "kotlin"
		} else if s.file.groovy {
			lang = "groovy"
		} else if s.file.scala {
			lang = "scala"
		}
		heading := strings.Join(append([]string{s.owner}, s.springLabels()...), "  \n")
		if s.file.archive != "" {
			heading += " · " + s.file.archive
		}
		signature := s.signature
		if pattern, ok := s.file.patterns[s]; ok {
			if typ := idx.scalaPatternType(s, pattern, 0); typ != "" {
				signature = s.name + ": " + typ
			}
		}
		parts = append(parts, heading+"\n\n```"+lang+"\n"+signature+"\n```")
	}
	return &Hover{Contents: strings.Join(parts, "\n\n"), Range: r.span}
}

func (idx *Index) Symbols(uri, query string) []SymbolInfo {
	out := []SymbolInfo{}
	query = strings.ToLower(query)
	collect := func(f *file) {
		for _, s := range f.symbols {
			if uri == "" {
				for _, label := range s.springLabels() {
					if strings.Contains(strings.ToLower(label), query) {
						out = append(out, SymbolInfo{Name: label, Kind: s.kind, Location: s.location(), Container: s.path()})
					}
				}
			}
			if (!s.local || s.scriptLocal) && (query == "" || strings.Contains(strings.ToLower(s.path()), query)) {
				out = append(out, SymbolInfo{Name: s.name, Kind: s.kind, Location: s.location(), Container: s.owner})
			}
		}
	}
	if uri != "" {
		if f := idx.files[uri]; f != nil {
			collect(f)
		}
	} else {
		for _, f := range idx.files {
			collect(f)
		}
	}
	slices.SortFunc(out, func(a, b SymbolInfo) int {
		if a.Location.URI != b.Location.URI {
			return cmp.Compare(a.Location.URI, b.Location.URI)
		}
		return compare(a.Location.Range.Start, b.Location.Range.Start)
	})
	return out
}

// Implementations follows declared inheritance to workspace declarations.
func (idx *Index) Implementations(uri string, p Position) []Location {
	_, targets := idx.target(uri, p)
	out := []Location{}
	seen := map[*symbol]bool{}
	for _, target := range targets {
		for _, bean := range idx.injected(target) {
			if !seen[bean] {
				seen[bean] = true
				out = append(out, bean.location())
			}
		}
		base := target.owner
		if target.isType() {
			base = target.path()
		} else if target.kind != method {
			continue
		}
		for _, f := range idx.files {
			for _, s := range f.symbols {
				if s.local || seen[s] {
					continue
				}
				var owner string
				if target.isType() && s.isType() {
					owner = s.path()
				} else if idx.methodImplementation(target, s) {
					owner = s.owner
				} else {
					continue
				}
				if idx.derives(f, owner, base, map[string]bool{}) {
					seen[s] = true
					out = append(out, idx.definition(s))
				}
			}
		}
	}
	slices.SortFunc(out, compareLocations)
	return out
}

func (idx *Index) derives(f *file, owner, base string, visited map[string]bool) bool {
	if visited[owner] || owner == base {
		return false
	}
	visited[owner] = true
	for _, parent := range idx.bases(f, owner) {
		if parent == base || idx.derives(f, parent, base, visited) {
			return true
		}
	}
	return false
}
