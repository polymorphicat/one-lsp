package jvm

import (
	"bytes"
	"slices"
	"strings"
	"unicode"
)

// DeclarationHints finds possible suppliers of a receiver type when the
// type and file names differ. False positives (including comments) are OK:
// only the normal parser and resolver may produce locations. Fall back to a
// full parse for unusual separators or an excessive number of candidates.
func DeclarationHints(path string, data []byte) ([]string, bool) {
	// Generated Scala sources can contain thousands of declarations.
	// Bound the per-file scratch list; the server separately caps the
	// retained per-session hints, after compacting overloads.
	const maxHints = 8192
	words := []string{"class", "interface", "record", "enum"}
	if !strings.HasSuffix(path, ".java") {
		words = append(words, "object", "trait", "typealias", "fun", "def")
	}
	var names []string
	for _, word := range words {
		rest := data
		for {
			i := bytes.Index(rest, []byte(word))
			if i < 0 {
				break
			}
			rest = rest[i+len(word):]
			if len(rest) == 0 || rest[0] > ' ' && rest[0] != '/' && rest[0] != '`' {
				continue
			}
			rest = bytes.TrimLeft(rest, " \t\n\r\f")
			if bytes.HasPrefix(rest, []byte("/*")) || bytes.HasPrefix(rest, []byte("//")) || len(names) >= maxHints {
				return nil, false
			}
			// A Kotlin extension is named by the function after the receiver.
			// Recording the receiver as a new class loads every extension of it.
			decl := rest
			if word == "fun" {
				if len(decl) > 1024 {
					decl = decl[:1024]
				}
				if end := bytes.IndexAny(decl, "(\n{"); end >= 0 && decl[end] == '(' {
					if dot := bytes.LastIndexByte(decl[:end], '.'); dot >= 0 {
						decl = decl[dot+1:]
					}
				}
			}
			if name := hintName(decl); name != "" {
				names = append(names, name)
			}
		}
	}
	return names, true
}

func hintName(src []byte) string {
	if len(src) > 0 && src[0] == '`' {
		if end := bytes.IndexByte(src[1:], '`'); end >= 0 {
			return string(src[1 : 1+end])
		}
		return ""
	}
	end := bytes.IndexFunc(src, func(c rune) bool {
		return c != '_' && c != '$' && !unicode.IsLetter(c) && !unicode.IsDigit(c) && !unicode.IsMark(c)
	})
	if end < 0 {
		end = len(src)
	}
	return string(src[:end])
}

// ReferenceName is a necessary spelling in a source file that can refer to
// this declaration. Aliases must still name the original in their import.
// Leave inherited members, synthetic accessors and overloaded targets to the
// exhaustive resolver.
func (idx *Index) ReferenceName(uri string, at Position) string {
	_, targets := idx.target(uri, at)
	if len(targets) != 1 && !scalaImportPair(targets) {
		return ""
	}
	s := targets[0]
	if s.file.archive != "" || s.file.gradle || s.file.build != "" || s.local || s.extension != "" || s.link != nil {
		return ""
	}
	if s.file.groovy {
		// An alias still spells its class or method in an import. A
		// property can also be used without spelling its accessor.
		if s.isType() && s.owner == s.file.pkg || s.kind == method && s.static && !(s.maxArgs == 0 && prefixed(s.name, "get")) {
			return s.name
		}
		return ""
	}
	if s.file.scala {
		// Top-level types and their companion objects share a spelling.
		// Alias imports must spell the original type as well.
		if s.isType() && s.owner == s.file.pkg {
			return s.name
		}
		return ""
	}
	if s.file.kotlin && s.kind == function && s.owner == s.file.pkg {
		return s.name
	}
	if !s.static || s.kind != method || s.maxArgs == 0 && s.typ != "void" && prefixed(s.name, "get") {
		return ""
	}
	for _, owner := range s.file.symbols {
		if owner.final && owner.path() == s.owner {
			return s.name
		}
	}
	return ""
}

// ReferenceOwners uses a request-local view to collect missing inputs of the
// real resolver, including return types and bases. It never installs files
// while References is iterating over the index.
func (idx *Index) ReferenceOwners(uri string, at Position) map[string]bool {
	view := *idx
	view.needed = make(map[string]bool)
	view.References(uri, at, false)
	idx.lastRefs = view.lastRefs
	return view.needed
}

// The on-demand resolver can revisit all loaded files several times as it
// discovers new receiver types. Remember one spelling, including aliases,
// per session. Never cache resolutions: attaching a file or changing the
// classpath can change a match even in a file that did not change.
type referenceCandidates struct {
	name  string
	files map[*file][]*reference
}

func (idx *Index) candidates(names map[string]bool, local bool) *referenceCandidates {
	if local || len(names) != 1 {
		return nil
	}
	for name := range names {
		if idx.lastRefs == nil || idx.lastRefs.name != name {
			idx.lastRefs = &referenceCandidates{name: name, files: make(map[*file][]*reference)}
		}
	}
	return idx.lastRefs
}

func (c *referenceCandidates) forFile(f *file, names map[string]bool) []*reference {
	if c != nil {
		if hits, ok := c.files[f]; ok {
			return hits
		}
	}
	// Imported aliases are local spellings, not extra target declarations.
	var aliases map[string]bool
	for local, path := range f.imports {
		_, imported := split(path)
		if local != imported && names[imported] {
			if aliases == nil {
				aliases = make(map[string]bool)
			}
			aliases[local] = true
		}
	}

	var hits []*reference
	if c != nil && aliases == nil {
		for _, r := range f.refs {
			if r.name == c.name {
				hits = append(hits, r)
			}
		}
	} else {
		for _, r := range f.refs {
			if names[r.name] || aliases[r.name] {
				hits = append(hits, r)
			}
		}
	}
	if c != nil {
		c.files[f] = hits
	}
	return hits
}

// KotlinCall returns a possible top-level function for an unqualified
// invocation. Inherited members and implicit receivers need the normal
// dependency walk even if a visible package function has the same name.
func (idx *Index) KotlinCall(uri string, at Position) (path, name string) {
	f := idx.files[uri]
	if f == nil || !f.kotlin || f.gradle || f.partial {
		return "", ""
	}
	r := f.at(at)
	if r == nil || r.qualified || r.decl != nil || r.arity() < 0 || r.implicit != "" || f.local(r.name, at) != nil {
		return "", ""
	}
	if r.owner != f.pkg {
		for _, s := range f.symbols {
			if s.isType() && s.path() == r.owner && len(s.bases) != 0 {
				return "", ""
			}
		}
	}
	path = f.imports[r.name]
	if path == "" {
		return join(f.pkg, r.name), r.name
	}
	_, name = split(path)
	return path, name
}

// KotlinCallHit is valid only after all Kotlin sources spelling the name
// were considered. With competing arity-compatible overloads, the argument
// types (and therefore transitive dependencies) may decide the result.
func (idx *Index) KotlinCallHit(uri string, at Position, path string) bool {
	f := idx.files[uri]
	if f == nil {
		return false
	}
	r := f.at(at)
	if r == nil || len(idx.lookup(f, path, r.arity())) != 1 {
		return false
	}
	_, hits := idx.target(uri, at)
	if len(hits) != 1 {
		return false
	}
	s := hits[0]
	return s.file.kotlin && s.file.archive == "" && s.kind == function && s.owner == s.file.pkg && s.path() == path && s.extension == ""
}

// MissingScalaName returns a spelling that any as-yet unloaded Scala source
// binding this selector or bare type must contain. Leave aliases, wildcard
// imports, local imports, non-ASCII names and external classes to the resolver.
func (idx *Index) MissingScalaName(uri string, at Position) string {
	f := idx.files[uri]
	if f == nil || !f.scala || f.partial || len(f.stars) != 0 || strings.HasSuffix(uri, ".sbt") {
		return ""
	}
	var name string
	var span Range
	site := f.importAt(at)
	if site != nil {
		if site.star || site.qualifier || site.scoped != nil || site.name != site.span {
			return ""
		}
		_, name = split(site.path)
		span = site.name
		if f.imports[name] != site.path {
			return ""
		}
	} else {
		r := f.at(at)
		if r == nil || r.qualified || r.scalaTerm || r.decl != nil || r.label || f.imports[r.name] != "" || f.local(r.name, at) != nil {
			return ""
		}
		if _, found := f.scalaImportAt(r); found {
			return ""
		}
		name, span = r.name, r.span
	}
	// The parser strips backticks. Check the source width as well as the
	// decoded name before using a literal byte filter.
	if name == "" || span.Start.Line != span.End.Line || int(span.End.Character-span.Start.Character) != len(name) {
		return ""
	}
	for _, ch := range name {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_') {
			return ""
		}
	}
	if lib := idx.binding(f); lib != nil {
		if site == nil {
			// A base class can supply a nested type in a different package.
			if lib.classes.HasSimpleName(name) {
				return ""
			}
		} else {
			// A final selector can name a class or a member. Loading a new
			// source may make a relative import visible in an enclosing package.
			path := strings.TrimPrefix(site.path, "_root_.")
			owner, _ := split(path)
			external := func(pkg string) bool {
				return lib.classes.Has(join(pkg, path)) || lib.classes.Has(join(pkg, owner))
			}
			if external("") || external(f.pkg) || slices.ContainsFunc(f.scalaPackages, external) {
				return ""
			}
		}
	}
	// Existing members, including overlays, might become reachable when a
	// base type, package or receiver is loaded. Never discard that search.
	for _, group := range idx.members {
		if len(group[name]) != 0 {
			return ""
		}
	}
	return name
}
