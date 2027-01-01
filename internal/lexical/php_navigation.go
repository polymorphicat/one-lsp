package lexical

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// The PHP scanner keeps a local's declared type only while the binding
// remains stable. Resolve it using the current workspace, including edits.
func (idx *Index) PHPTypeDefinition(uri string, at protocol.Position, load func(string)) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	r, ok := f.refAt(at)
	if !ok || f.php == nil {
		return nil
	}
	lookup := idx.phpLookup(f, f, load)
	name := f.php.locals[r.target.span].typ
	if r.target.module == qualified {
		name = r.target.name
		if key, method := strings.CutPrefix(name, phpInstance); method {
			q, leaf := phpDispatch(key)
			receiver := lookup.receiver(q)
			name = lookup.member(receiver, phpStep{leaf, phpMethodKind}).member.result
			if name == "static" {
				name = receiver.owner
			}
		}
	}
	if name == "" || strings.HasPrefix(name, phpCollection) || lookup.resolve(name) == nil {
		return nil
	}
	return []protocol.Location{idx.phpTarget(f, name)}
}

type phpSlot struct {
	owner, method string
	signature     phpSignature
}

// Find the receiver of the call separately from the declaration providing
// its signature. A method inherited by Child must not select Child's siblings.
func (idx *Index) phpSlotAt(f *file, hit ref) phpSlot {
	loc := idx.resolve(f, hit)
	source := idx.files[protocol.FilePath(loc.URI)]
	if source == nil || source.php == nil {
		return phpSlot{}
	}
	for name, binding := range source.exports {
		if binding.span != loc.Range || binding.module != "" {
			continue
		}
		if source.php.types[name] != nil && idx.phpTarget(f, name) == loc {
			return phpSlot{owner: name}
		}
		sig := source.php.signatures[loc.Range]
		dot := strings.LastIndexByte(name, '.')
		if !sig.method || !sig.valid || !sig.public || dot < 0 {
			break
		}
		owner := name[:dot]
		if key, ok := strings.CutPrefix(hit.target.name, phpInstance); ok {
			q, _ := phpDispatch(key)
			owner = idx.phpLookup(f, f, nil).receiver(q).owner
		}
		if idx.phpTarget(f, owner).URI != "" {
			return phpSlot{owner: owner, method: name[dot+1:], signature: sig}
		}
	}
	return phpSlot{}
}

// Retain edges only from unambiguous, same-root declarations. An interface
// may extend another interface and a concrete subclass may inherit its
// implementation from an abstract parent or a trait.
func (idx *Index) phpChildren(ctx context.Context, f *file) map[string][]string {
	children := map[string][]string{}
	related := idx.RelatedFiles(protocol.FilePath(f.uri))
	for path, dep := range idx.files {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		if dep.php == nil || !related(path) {
			continue
		}
		for name, t := range dep.php.types {
			if idx.phpTarget(f, name).URI != dep.uri {
				continue
			}
			if t.parent != "" {
				children[t.parent] = append(children[t.parent], name)
			}
			for _, parents := range [][]string{t.bases, t.interfaces} {
				for _, parent := range parents {
					if parent != "" {
						children[parent] = append(children[parent], name)
					}
				}
			}
		}
	}
	return children
}

func (s phpSlot) accepts(candidate phpSignature) bool {
	want := s.signature
	if !candidate.method || !candidate.valid || !candidate.body || !candidate.public || candidate.static != want.static ||
		candidate.required > want.required || len(candidate.parameters) < len(want.parameters) {
		return false
	}
	for i, raw := range want.parameters {
		got := candidate.parameters[i]
		if raw == got || got == "" || got == "mixed" {
			continue
		}
		if raw == "" || raw == "mixed" || phpNonNull(raw) != phpNonNull(got) || raw != phpNonNull(raw) && got == phpNonNull(got) {
			return false
		}
	}
	return true
}

func (idx *Index) phpImplementation(f *file, class string, slot phpSlot) protocol.Location {
	lookup := idx.phpLookup(f, f, nil)
	t := lookup.resolve(class)
	if t == nil || !t.concrete {
		return protocol.Location{}
	}
	if slot.method == "" {
		if class == slot.owner {
			return protocol.Location{}
		}
		return idx.phpTarget(f, class)
	}
	match := lookup.find(class, phpStep{slot.method, phpMethodKind})
	if match.class == "" {
		return protocol.Location{}
	}
	loc, unique := idx.memberAt(f, lookup.root, match.class+"."+match.member.name, protocol.Location{})
	if !unique || loc.URI == "" {
		return protocol.Location{}
	}
	decl := idx.files[protocol.FilePath(loc.URI)]
	if decl == nil || decl.php == nil || !slot.accepts(decl.php.signatures[loc.Range]) {
		return protocol.Location{}
	}
	return loc
}

func (idx *Index) PHPImplementations(ctx context.Context, uri string, at protocol.Position) []protocol.Location {
	f := idx.files[protocol.FilePath(uri)]
	hit, ok := f.refAt(at)
	if !ok || f.php == nil {
		return nil
	}
	slot := idx.phpSlotAt(f, hit)
	if slot.owner == "" {
		return nil
	}
	children := idx.phpChildren(ctx, f)
	queue := []string{slot.owner}
	seen := make(map[string]bool)
	hits := make(map[protocol.Location]bool)
	for len(queue) > 0 {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		key := queue[0]
		queue = queue[1:]
		if seen[key] {
			continue
		}
		seen[key] = true
		if site := idx.phpImplementation(f, key, slot); site.URI != "" {
			hits[site] = true
		}
		queue = append(queue, children[key]...)
	}
	out := slices.Collect(maps.Keys(hits))
	sortLocations(out)
	return out
}
