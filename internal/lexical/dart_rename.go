package lexical

import (
	"context"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// A simple textual edit cannot rewrite a dynamic receiver or an override
// family safely. Refuse those cases before staging the ordinary rebind check.
func (idx *Index) safeDartRename(ctx context.Context, f *file, span protocol.Range, old, next string) bool {
	decl := f.dart.decls[span]
	if decl.static || decl.kind != dartField && decl.kind != dartMethod {
		return true
	}
	key, _, ok := strings.Cut(decl.key, ".")
	if !ok {
		return false
	}
	class := dartExport(f, key)
	if class.file == nil {
		return false
	}
	imported := cacheDartModules(idx.imported)
	q := newDartLookup(imported)
	for base := q.parent(class); base.file != nil; base = q.parent(base) {
		prefix := base.decl().key + "."
		if dartExport(base.file, prefix+old).file != nil || dartExport(base.file, prefix+next).file != nil {
			return false
		}
	}
	if q.steps <= 0 {
		return false
	}
	related := idx.RelatedFiles(protocol.FilePath(f.uri))
	for path, other := range idx.files {
		if ctx.Err() != nil {
			return false
		}
		if other.dart == nil || !related(path) {
			continue
		}
		for name, site := range other.exports {
			owner, member, ok := strings.Cut(name, ".")
			if !ok || member != old && member != next || other == f && owner == key || other.dart.decls[site.span].static {
				continue
			}
			q := newDartLookup(imported)
			for base := q.parent(dartExport(other, owner)); base.file != nil; base = q.parent(base) {
				if base == class {
					return false
				}
			}
			if q.steps <= 0 {
				return false
			}
		}
		for _, r := range other.refs {
			if r.target.module != dartName || dartLeaf(r.target.name) != old {
				continue
			}
			name := strings.TrimPrefix(r.target.name, "?.")
			if strings.Contains(name, ".") && newDartLookup(imported).resolve(other, r.target).file == nil {
				return false
			}
		}
	}
	return true
}
