package jvm

import (
	"slices"
	"strings"
)

// An import is a binding, not a series of receiver expressions. Keep its
// original spelling range separate from the symbol's reference range.
type importSite struct {
	path            string
	span, name      Range
	star, qualifier bool
	scoped          *scalaImportScope
}

func (b *builder) kotlinPath(n *node) (string, *node) {
	if n == nil {
		return "", nil
	}
	var path strings.Builder
	var last *node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		id := n.NamedChild(i)
		if id.Kind() != "identifier" {
			continue
		}
		if id.IsMissing() {
			return "", nil
		}
		if last != nil {
			path.WriteByte('.')
		}
		path.WriteString(strings.Trim(b.text(id), "`"))
		last = id
	}
	return path.String(), last
}

func (b *builder) kotlinImport(n *node) {
	qualified := child(n, "qualified_identifier")
	path, last := b.kotlinPath(qualified)
	if last == nil || path == "" {
		return
	}
	site := importSite{path: path, span: b.span(qualified), name: b.span(last), star: childToken(n, "*")}
	if site.star {
		b.stars = append(b.stars, path)
		site.span.End = b.span(n).End
	} else {
		_, local := split(path)
		if alias := child(n, "identifier"); alias != nil {
			local = strings.Trim(b.text(alias), "`")
			site.span.End = b.span(alias).End
		}
		b.imports[local] = path
	}
	b.importSites = append(b.importSites, site)
}

func (f *file) importAt(p Position) *importSite {
	i, _ := slices.BinarySearchFunc(f.importSites, p, func(site importSite, pos Position) int {
		return compare(site.span.End, pos)
	})
	if i < len(f.importSites) && compare(f.importSites[i].span.Start, p) <= 0 {
		return &f.importSites[i]
	}
	return nil
}

// A Scala import such as Labels.* can be relative to the current package.
func (idx *Index) importPath(f *file, path string) string {
	if f.scala {
		if absolute, ok := strings.CutPrefix(path, "_root_."); ok {
			return absolute
		}
		if f.pkg == "" {
			return path
		}
		first, _, _ := strings.Cut(path, ".")
		if idx.known(f, join(f.pkg, first)) {
			return join(f.pkg, path)
		}
		// `package a; package b` opens both a and a.b. A single
		// `package a.b` does not import the contents of a.
		for i := len(f.scalaPackages) - 1; i >= 0; i-- {
			if pkg := f.scalaPackages[i]; idx.known(f, join(pkg, first)) {
				return join(pkg, path)
			}
		}
	}
	return path
}

func (idx *Index) importTargets(f *file, site *importSite) []*symbol {
	target := idx.importPath(f, site.path)
	if site.scoped != nil {
		if site.star {
			return nil
		}
		return idx.scalaImported(f, site, &reference{scalaTerm: site.qualifier}, 0)
	}
	if !site.star {
		// In particular, an imported extension has no receiver at this site.
		targets := idx.selectTargets(f, &reference{scalaTerm: site.qualifier}, idx.lookup(f, target, -1), 0)
		if f.groovy && len(targets) > 1 {
			return nil
		}
		return targets
	}
	// Star imports have no single declaration. Offer the distinct declarations
	// actually used from this package, without expanding a whole classpath.
	var out []*symbol
	seen := map[Location]bool{}
	for _, r := range f.refs {
		if r.decl != nil || f.imports[r.name] != "" {
			continue
		}
		for _, s := range idx.resolve(f, r, 0) {
			// A fully qualified use does not depend on a wildcard. Receiver
			// extensions are imported even when invoked on an explicit receiver.
			if s.owner != target || (r.qualified && s.extension == "") || seen[s.location()] {
				continue
			}
			seen[s.location()] = true
			out = append(out, s)
			if len(out) == 64 {
				return out
			}
		}
	}
	return out
}

// ImportDependency is only called after a local definition lookup. A
// signature URI can be mapped back to the exact selected JAR. Any source
// result (or declarations spread over several JARs) ends the search.
func (idx *Index) ImportDependency(uri string, p Position, defs []Location) (root, path, binary string) {
	f := idx.files[uri]
	lib := idx.binding(f)
	if lib == nil {
		return "", "", ""
	}
	site := f.importAt(p)
	if site == nil || site.star {
		return "", "", ""
	}
	for _, loc := range defs {
		doc := idx.classDocument(loc.URI)
		if doc == nil {
			return "", "", ""
		}
		jar := doc.lib.classes.ArchivePath(doc.name)
		if jar == "" || binary != "" && binary != jar {
			return "", "", ""
		}
		binary = jar
	}
	return lib.root, site.path, binary
}
