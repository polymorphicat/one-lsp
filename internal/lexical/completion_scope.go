package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
	ts "github.com/tree-sitter/go-tree-sitter"
)

func (b *builder) completionAt(id *ts.Node) bool {
	if b.pyCursor == nil || id == nil || id.IsMissing() {
		return false
	}
	r := b.span(id)
	return r.Contains(*b.pyCursor) || r.End == *b.pyCursor
}

// Snapshot just the cursor's environment before subsequent declarations
// replace bindings. A shadowing ambiguity must also hide an outer name.
func visibleNames(s *scope) *scope {
	visible := &scope{}
	for ; s != nil; s = s.parent {
		for name, t := range s.names {
			if _, seen := visible.names[name]; !seen {
				visible.put(name, t)
			}
		}
	}
	return visible
}

// Match the actual source token, including dots in R names, apostrophes in
// Haskell and punctuation in Clojure. A default word range can split them.
func (idx *Index) completeScopedNames(path, text string, at protocol.Position, end int) []protocol.Completion {
	lang := Language(path)
	dot := (lang == "sql" || lang == "haskell") && strings.HasSuffix(text[:end], ".")
	if dot {
		text = text[:end] + "_" + text[end:]
	}
	b, err := idx.scanTreeAt(path, []byte(text), &at)
	if err != nil || len(b.uses) != 1 {
		return nil
	}
	u := b.uses[0]
	replace := u.span
	prefix, _, ok := (&protocol.IdentifierCursor{Text: text}).Read(protocol.Range{Start: replace.Start, End: at})
	if dot {
		if replace.Start != at || replace.End.Line != at.Line || replace.End.Character <= at.Character {
			return nil
		}
		replace.End.Character-- // Remove the temporary identifier.
	} else if !ok {
		return nil
	}
	kind, detail, filter := 6, "local", ""
	switch b.lang {
	case "r":
		if strings.HasPrefix(u.name, rCallPrefix) {
			kind, detail, filter = 3, "local function", rCallPrefix
		}
	case "sql":
		prefix = strings.ToLower(prefix)
		kind, detail = 22, "table"
		if strings.HasPrefix(u.name, sqlColumn) {
			kind, detail = 5, "column"
		}
	}

	var items suggestions
	add := func(name, origin string) {
		items.list = append(items.list, protocol.Completion{
			Label: name, Kind: kind, Detail: origin,
			TextEdit: &protocol.TextEdit{Range: replace, NewText: name},
		})
	}
	var declarations []protocol.Range
	for key, t := range u.scope.names {
		name, ok := strings.CutPrefix(key, filter)
		if !ok || !strings.HasPrefix(name, prefix) || strings.ContainsAny(name, "\x00\r\n\"") {
			continue
		}
		if b.lang == "clojure" || b.lang == "haskell" {
			switch t.module {
			case ambiguous:
			case qualified:
				ns, _, _ := strings.Cut(t.name, "/")
				add(name, ns)
			case "":
				add(name, detail)
			default:
				add(name, t.module)
			}
		} else if t.module == "" && t.span != (protocol.Range{}) {
			declarations = append(declarations, t.span)
		}
	}
	// Read once in source order to retain SQL spelling and skip R bindings
	// requiring backticks. No source strings are stored on the shared file.
	slices.SortFunc(declarations, func(a, b protocol.Range) int { return protocol.Compare(a.Start, b.Start) })
	cursor := protocol.IdentifierCursor{Text: text}
	for _, decl := range declarations {
		if raw, _, ok := cursor.Read(decl); ok && !strings.HasPrefix(raw, "`") {
			add(raw, detail)
		}
	}
	return items.sorted()
}
