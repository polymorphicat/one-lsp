package jvm

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

var (
	errRenameTarget   = errors.New("select a single editable JVM source declaration or reference")
	errRenameConflict = errors.New("the new name conflicts with a JVM declaration, import or reference")
	errRenameUnsafe   = errors.New("cannot safely rename overloaded, inherited, generated or unresolved JVM references")
)

func (idx *Index) editable(f *file) bool {
	return f != nil && f.archive == "" && f.build != "maven" && !f.partial && idx.files[f.uri] == f && protocol.FilePath(f.uri) != ""
}

// RenameSites uses the same declaration identities as navigation. A reference
// search may include aliases, generated getters or several overloads, none of
// which can safely be replaced by the same text edit.
func (idx *Index) RenameSites(ctx context.Context, uri string, at Position, newName string) (string, Range, []Location, error) {
	if err := ctx.Err(); err != nil {
		return "", Range{}, nil, err
	}
	f := idx.files[uri]
	if !idx.editable(f) {
		return "", Range{}, nil, errRenameTarget
	}
	site := f.importAt(at)
	if site != nil && (site.star || !site.name.Contains(at)) {
		return "", Range{}, nil, errRenameTarget
	}
	r, targets := idx.target(uri, at)
	if r == nil || len(targets) != 1 {
		return "", Range{}, nil, errRenameTarget
	}
	span := r.span
	if site != nil {
		span = site.name
	}
	s := targets[0]
	if !span.Contains(at) || !idx.editable(s.file) || s.name != r.name || s.link != nil || s.name == "" {
		return "", Range{}, nil, errRenameTarget
	}
	// Backticks are part of the stored source range but not the symbol name.
	width := uint32(len(utf16.Encode([]rune(s.name))))
	if !plainIdentifier(span, width) || !plainIdentifier(s.selection, width) {
		return "", Range{}, nil, errRenameUnsafe
	}
	if newName == s.name {
		newName = ""
	}
	if err := idx.checkRename(s, newName); err != nil {
		return "", Range{}, nil, err
	}
	if newName == "" {
		return s.name, span, nil, nil
	}
	names := map[string]bool{}
	s.bindings(func(_, name string) { names[name] = true })
	if names[newName] {
		return "", Range{}, nil, errRenameConflict
	}
	plan := renamePlan{target: s, newName: newName, names: names, sites: []Location{s.location()}}
	// A local variable never escapes its file. Kotlin and Scala parameters
	// also have references at named argument labels in other files.
	if s.local && !s.namedParameter() {
		if err := plan.scan(ctx, idx, s.file); err != nil {
			return "", Range{}, nil, err
		}
	} else {
		for _, file := range idx.files {
			if err := plan.scan(ctx, idx, file); err != nil {
				return "", Range{}, nil, err
			}
		}
	}
	for _, loc := range plan.sites {
		if !plainIdentifier(loc.Range, width) {
			return "", Range{}, nil, errRenameUnsafe
		}
	}
	slices.SortFunc(plan.sites, compareLocations)
	return s.name, span, plan.sites, nil
}

func plainIdentifier(span Range, width uint32) bool {
	return span.Start.Line == span.End.Line && span.Start.Character+width == span.End.Character
}

func (s *symbol) namedParameter() bool {
	if !s.local || !s.file.kotlin && !s.file.scala {
		return false
	}
	fn := s.file.caller(s.selection.Start)
	return fn != nil && s.scope == fn.extent
}

func (idx *Index) checkRename(s *symbol, newName string) error {
	if s.local {
		if _, pattern := s.file.patterns[s]; pattern && newName != "" && !scalaVariable(newName) {
			return errRenameUnsafe
		}
		if s.kind != variable {
			return errRenameUnsafe
		}
		if s.namedParameter() {
			if err := idx.checkRename(s.file.caller(s.selection.Start), ""); err != nil {
				return err
			}
		}
		for _, other := range s.file.symbols {
			if other != s && other.local && other.name == newName &&
				(s.scope.Contains(other.selection.Start) || other.scope.Contains(s.selection.Start)) {
				return errRenameConflict
			}
		}
		return nil
	}
	// Groovy properties have generated accessors and map-style construction.
	if s.file.groovy && s.kind == field && !s.jvmField {
		return errRenameUnsafe
	}
	// Java and Groovy type renames can require file moves and constructor edits.
	if s.isType() && !s.file.kotlin && !s.file.scala {
		return errRenameUnsafe
	}
	if s.extension != "" {
		owner := idx.extensionClass(s)
		// A real member wins over a same-name extension. Without a
		// complete overload set its calls cannot safely be separated.
		if owner == "" || len(idx.member(s.file, owner, s.name, -1, map[string]bool{})) != 0 {
			return errRenameUnsafe
		}
		if newName != "" && len(idx.member(s.file, owner, newName, -1, map[string]bool{})) != 0 {
			return errRenameConflict
		}
	}
	for _, mod := range strings.Fields(s.signature) {
		switch mod {
		case "@Override", "override", "operator", "expect", "actual":
			return errRenameUnsafe
		}
	}
	// Include facade bindings and accessor names without modifying a symbol
	// that may be shared with other sessions.
	conflict := func(name string) bool {
		proposed := *s
		proposed.name = name
		found := false
		proposed.bindings(func(owner, spelling string) {
			for _, other := range idx.members[owner][spelling] {
				if other == s || !visible(s.file, other) && !visible(other.file, s) {
					continue
				}
				if name == s.name && (other.file == s.file && idx.independentJavaOverload(s, other) ||
					s.extension != "" && idx.independentExtensions(s, other)) {
					continue
				}
				found = true
			}
		})
		return found
	}
	if conflict(s.name) {
		return errRenameUnsafe
	}
	if newName != "" && (conflict(newName) || s.file.imports[newName] != "") {
		return errRenameConflict
	}
	if s.owner != s.file.pkg {
		for _, base := range idx.bases(s.file, s.owner) {
			for _, parent := range idx.member(s.file, base, s.name, -1, map[string]bool{}) {
				if !idx.independentJavaOverload(s, parent) {
					return errRenameUnsafe
				}
			}
			if newName != "" && len(idx.member(s.file, base, newName, -1, map[string]bool{})) > 0 {
				return errRenameConflict
			}
		}
	}
	return nil
}

type renamePlan struct {
	target  *symbol
	newName string
	names   map[string]bool
	sites   []Location
}

func (p *renamePlan) imports(idx *Index, f *file) (bool, error) {
	s := p.target
	if s.local {
		return false, nil
	}
	direct := false
	for _, site := range f.importSites {
		if s.isType() && (strings.HasPrefix(site.path, s.path()+".") || site.star && site.path == s.path()) {
			// Import sites store only their final identifier's span.
			return false, errRenameUnsafe
		}
		_, name := split(site.path)
		if site.star || !p.names[name] {
			continue
		}
		targets := idx.importTargets(f, &site)
		if !slices.Contains(targets, s) {
			continue
		}
		if len(targets) != 1 || name != s.name {
			return false, errRenameUnsafe
		}
		if f.imports[name] == site.path {
			if site.name.End != site.span.End {
				// An explicit alias identical to its original spelling.
				return false, errRenameUnsafe
			}
			if f.imports[p.newName] != "" {
				return false, errRenameConflict
			}
			direct = true
		}
		p.sites = append(p.sites, Location{URI: f.uri, Range: site.name})
	}
	return direct, nil
}

func (p *renamePlan) scan(ctx context.Context, idx *Index, f *file) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := p.target
	before := len(p.sites)
	direct, err := p.imports(idx, f)
	if err != nil {
		return err
	}
	for i, r := range f.refs {
		if i%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		if r.name != p.newName && !p.names[r.name] {
			continue
		}
		if err := p.checkCapture(idx, f, r, direct); err != nil {
			return err
		}
		if r.decl != nil || r.name == p.newName || s.local && !r.label && (s.file != f || !s.scope.Contains(r.span.Start)) {
			continue
		}
		targets := idx.resolve(f, r, 0)
		if len(targets) == 0 && p.unresolved(idx, f, r, direct) {
			return errRenameUnsafe
		}
		if !slices.Contains(targets, s) {
			continue
		}
		if len(targets) != 1 || r.name != s.name {
			return errRenameUnsafe
		}
		if !f.kotlin && s.file.kotlin && s.kind == field && !s.jvmField {
			// Even isFoo() may need a different JVM spelling after an edit.
			return errRenameUnsafe
		}
		probe := *r
		probe.name = p.newName
		if len(idx.resolve(f, &probe, 0)) != 0 || (!r.qualified || s.extension != "") && !r.label && f.imports[p.newName] != "" {
			return errRenameConflict
		}
		p.sites = append(p.sites, Location{URI: f.uri, Range: r.span})
	}
	if len(p.sites) != before && !idx.editable(f) {
		return errRenameUnsafe
	}
	return nil
}

// Check the inverse direction too: a new name can shadow existing uses
// even when looking it up at each proposed edit reports no conflict.
func (p *renamePlan) checkCapture(idx *Index, f *file, r *reference, direct bool) error {
	s := p.target
	if r.decl != nil {
		if !s.local && s.owner != s.file.pkg && !r.decl.local &&
			idx.derives(f, r.decl.owner, s.owner, map[string]bool{}) &&
			!idx.independentJavaOverload(s, r.decl) {
			return errRenameUnsafe
		}
		if direct && !r.decl.local && r.decl.owner == f.pkg && r.name == p.newName {
			return errRenameConflict
		}
		return nil
	}
	if r.name != p.newName || r.label {
		return nil
	}
	if r.qualified {
		if s.availableExtension(f, direct) && idx.extensionFor(s, idx.receiver(f, r.receiver, 1)) {
			return errRenameConflict
		}
		return nil
	}
	if s.local && s.file == f && s.scope.Contains(r.span.Start) ||
		!s.local && visible(f, s) && (direct || r.owner == s.owner || s.owner == f.pkg) {
		return errRenameConflict
	}
	return nil
}

// A partially understood call through a receiver must not silently turn a
// workspace rename into a declaration-only edit.
func (p *renamePlan) unresolved(idx *Index, f *file, r *reference, direct bool) bool {
	s := p.target
	if r.label {
		if !s.namedParameter() || r.receiver == nil {
			return false
		}
		return s.file.caller(s.selection.Start).name == r.receiver.name
	}
	if s.local || !visible(f, s) {
		return false
	}
	if r.qualified {
		owner := idx.receiver(f, r.receiver, 1)
		if s.availableExtension(f, direct) {
			return owner == "" || idx.extensionFor(s, owner)
		}
		return owner == s.owner || owner == "" && s.owner != s.file.pkg
	}
	return direct || r.owner == s.owner || s.owner == f.pkg || slices.Contains(f.stars, s.owner)
}
