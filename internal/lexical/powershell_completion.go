package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// PowerShell commands can contain hyphens. Replace the whole command token,
// but preserve the sigil and braces of a variable in the editor.
func (idx *Index) suggestPowerShell(f *file, b *builder, u use, at protocol.Position, items *suggestions) {
	text := string(b.src)
	replace := u.span
	variable := strings.HasPrefix(u.name, "$")
	kind := 3
	if variable {
		kind = 6
		raw, _, ok := (&protocol.IdentifierCursor{Text: text}).Read(replace)
		if !ok {
			return
		}
		replace.Start.Character++
		if strings.HasPrefix(raw, "${") {
			replace.Start.Character++
			replace.End.Character--
		}
	}
	prefix, _, ok := (&protocol.IdentifierCursor{Text: text}).Read(protocol.Range{Start: replace.Start, End: at})
	if !ok {
		return
	}
	prefix = strings.ToLower(prefix)
	if variable {
		prefix = "$" + prefix
	}

	// A local wins over a dot-sourced candidate. Preserve source spelling
	// without keeping the original buffer in the shared index.
	seen := map[string]bool{}
	add := func(raw, origin string) {
		if variable {
			raw = strings.TrimSuffix(strings.TrimPrefix(raw[1:], "{"), "}")
			if _, tail, ok := strings.Cut(raw, ":"); ok {
				raw = tail
			}
		}
		items.list = append(items.list, protocol.Completion{
			Label: raw, Detail: origin, Kind: kind,
			TextEdit: &protocol.TextEdit{Range: replace, NewText: raw},
		})
	}
	var locals []protocol.Range
	for s := u.scope; s != nil; s = s.parent {
		for key, t := range s.names {
			if t.module == "" && !seen[key] && strings.HasPrefix(key, prefix) && protocol.Compare(t.span.Start, u.span.Start) < 0 {
				seen[key] = true
				locals = append(locals, t.span)
			}
		}
	}
	slices.SortFunc(locals, func(a, b protocol.Range) int { return protocol.Compare(a.Start, b.Start) })
	cursor := protocol.IdentifierCursor{Text: text}
	for _, span := range locals {
		if raw, _, ok := cursor.Read(span); ok {
			add(raw, "local")
		}
	}
	b.uri, b.dir = f.uri, f.dir
	// A Pester test runs with its setup's environment. Follow the same
	// source position as navigation, including in this unsaved revision.
	from := u.span.Start
	if r, ok := b.file.refAt(from); ok && r.target.module == included {
		from = r.target.span.Start
	}
	sources, ok := idx.powerShellSources(b.file, from)
	if !ok {
		return
	}
	candidates := map[string]*file{}
	for _, dep := range sources[1:] {
		for key, t := range dep.exports {
			if seen[key] || !strings.HasPrefix(key, prefix) {
				continue
			}
			if _, duplicate := candidates[key]; duplicate || t.module != "" {
				candidates[key] = nil
			} else {
				candidates[key] = dep
			}
		}
	}
	for _, dep := range sources[1:] {
		for _, item := range dep.outline {
			key := strings.ToLower(item.name)
			if item.kind == 13 {
				key, _ = powerShellVariable(item.name)
			}
			if candidates[key] == dep && dep.exports[key].span == item.span {
				add(item.name, dep.uri)
			}
		}
	}
}
