package lexical

import (
	"strings"
	"unicode/utf16"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Member completion needs files declaring the receiver, even if the partial
// member name doesn't occur in them. Use only hints from the current revision.
func (idx *Index) CompletionOwner(path, text string, at protocol.Position) string {
	f := idx.files[path]
	if f == nil {
		return ""
	}
	if f.cs != nil {
		path, ok := f.csReceiver(text, at)
		if !ok {
			return ""
		}
		return path.hint()
	}
	receiver, ok := f.receiver(text, at)
	if !ok {
		return ""
	}
	if receiver.module == qualified {
		return receiver.name
	}
	if f.php != nil {
		return f.php.locals[receiver.span].typ
	}
	return ""
}

func (f *file) receiver(text string, at protocol.Position) (binding, bool) {
	prefix, end, ok := protocol.CompletionPrefix(text, at)
	if !ok {
		return binding{}, false
	}
	left := text[:end-len(prefix)]
	for _, op := range []string{"?->", "->", "::", "?.", "."} {
		if !strings.HasSuffix(left, op) {
			continue
		}
		n := uint32(len(op) + 1 + len(utf16.Encode([]rune(prefix))))
		if n > at.Character {
			break
		}
		at.Character -= n
		r, ok := f.refAt(at)
		return r.target, ok
	}
	return binding{}, false
}

// A C# extension can take the receiver's interface as its first parameter.
func (idx *Index) CompletionBases(path, owner string) []string {
	f := idx.files[path]
	if f == nil || f.cs == nil {
		return nil
	}
	_, typ := idx.csOwner(f, owner)
	var names []string
	for _, base := range typ.bases {
		names = append(names, lookupName(f.lang, base))
	}
	return names
}
