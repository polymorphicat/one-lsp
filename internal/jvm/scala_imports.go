package jvm

import "strings"

// A local import is visible only after its declaration and in this
// enclosing block. Keep its selector separate from file-wide aliases.
type scalaImportScope struct {
	owner, local string
	span         Range
}

func (f *file) scalaImportAt(r *reference) (*importSite, bool) {
	var found *importSite
	for i := range f.importSites {
		site := &f.importSites[i]
		scope := site.scoped
		if scope == nil || scope.local != r.name || !scope.span.Contains(r.span.Start) || compare(site.span.End, r.span.Start) > 0 {
			continue
		}
		if found != nil && found.scoped.span == scope.span {
			return nil, true
		}
		found = site
	}
	return found, found != nil
}

// A stable value may introduce path-dependent types. For a member declared
// in a base trait, check the bound narrowed by the importing subtype first.
func (idx *Index) scalaImportValue(f *file, site *importSite, name string) (*symbol, bool) {
	if local := f.local(name, site.name.Start); local != nil {
		return local, true
	}
	owner := site.scoped.owner
	r := &reference{name: name, owner: owner, span: site.name, scalaTerm: true}
	members := idx.scalaLookup(f, r, owner, false)
	if len(members) != 1 {
		return nil, len(members) > 0
	}
	return members[0], true
}

func (idx *Index) scalaImportReceiver(f *file, site *importSite, s *symbol, depth int) string {
	if s.isType() || s.mutable || s.callable() || s.typ == "" {
		return ""
	}
	if !s.local && s.owner != site.scoped.owner && !strings.Contains(s.typ, ".") {
		bounds := idx.scalaLookup(f, &reference{name: s.typ, span: site.name}, site.scoped.owner, false)
		if len(bounds) == 1 && bounds[0].isType() && bounds[0].typ != "" {
			return idx.scalaReceiverType(bounds[0], depth+1)
		}
	}
	return idx.scalaReceiverType(s, depth+1)
}

func (idx *Index) scalaImported(f *file, site *importSite, r *reference, depth int) []*symbol {
	prefix, name := split(site.path)
	if prefix == "" && site.qualifier {
		if value, found := idx.scalaImportValue(f, site, name); found {
			if value == nil {
				return nil
			}
			return []*symbol{value}
		}
	}
	if prefix != "" && !strings.Contains(prefix, ".") {
		if value, found := idx.scalaImportValue(f, site, prefix); found {
			if value == nil {
				return nil
			}
			owner := idx.scalaImportReceiver(f, site, value, depth)
			if owner == "" {
				return nil
			}
			return idx.selectTargets(f, r, idx.scalaMember(f, owner, name, r.arity(), false, map[string]bool{}), depth)
		}
	}
	return idx.selectTargets(f, r, idx.lookup(f, idx.importPath(f, site.path), r.arity()), depth)
}

// An explicit Scala selector can import both the type and the term of a
// single name. Companions must share a compilation unit and enclosing scope.
// A class and its companion also share a JVM path, so their nested declarations
// can have the same owner string while belonging to different scopes.
func scalaImportPair(targets []*symbol) bool {
	if len(targets) != 2 {
		return false
	}
	a, b := targets[0], targets[1]
	if !a.file.scala || a.file != b.file || a.owner != b.owner || a.name != b.name ||
		!a.isType() || !b.isType() || a.static == b.static {
		return false
	}
	if a.owner != a.file.pkg {
		for _, parent := range a.file.symbols {
			if parent.isType() && parent.path() == a.owner &&
				parent.extent.Contains(a.selection.Start) != parent.extent.Contains(b.selection.Start) {
				return false
			}
		}
	}
	return true
}
