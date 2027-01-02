package lexical

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	tsbridge "github.com/microsoft/typescript-go/one-lsp-bridge"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// RenameSites proposes edits only for references resolving to one declaration.
// Alias spellings are preserved. A prepare request reads just the selected
// document and its definition. No cache, source or live index is modified.
func (idx *Index) RenameSites(ctx context.Context, uri string, at protocol.Position, newName string, read func(string) (string, error)) (string, protocol.Range, []protocol.Location, error) {
	if err := ctx.Err(); err != nil {
		return "", protocol.Range{}, nil, err
	}
	f := idx.files[protocol.FilePath(uri)]
	selected, ok := f.refAt(at)
	if !ok || f.partial || f.lang == "cmake" {
		return "", protocol.Range{}, nil, fmt.Errorf("no editable identifier at cursor")
	}
	if cppSource(protocol.FilePath(uri)) && idx.cppOverload(f, at) {
		return idx.cppRename(ctx, f, at, newName, read)
	}
	defs := idx.Definition(uri, at)
	if len(defs) != 1 || defs[0].Range == (protocol.Range{}) {
		return "", protocol.Range{}, nil, fmt.Errorf("rename requires a unique declaration")
	}
	def := defs[0]
	target := idx.files[protocol.FilePath(def.URI)]
	if target == nil || target.partial {
		return "", protocol.Range{}, nil, fmt.Errorf("incomplete declaration in %s", def.URI)
	}
	text, err := read(def.URI)
	if err != nil {
		return "", protocol.Range{}, nil, err
	}
	name, _, offset, err := renameToken(&protocol.IdentifierCursor{Text: text}, target.lang, def.Range)
	if err != nil || name == "" {
		return "", protocol.Range{}, nil, fmt.Errorf("cannot verify declaration in %s", def.URI)
	}
	if ExportRenameOnly(target.lang) && (target.renameExport(def.Range, name) == "" || quotedExport(target.lang, text, offset)) {
		return "", protocol.Range{}, nil, fmt.Errorf("rename requires an unquoted, statically exported function or relation")
	}
	if err := idx.checkDeclaration(target, def.Range, name); err != nil {
		return "", protocol.Range{}, nil, err
	}
	if target.lang == "typescript" && tsbridge.NamespaceFunctionAt(protocol.FilePath(def.URI), text, offset) {
		// Its unqualified uses are local, but other modules can invoke
		// the same function through a property access on the namespace.
		return "", protocol.Range{}, nil, fmt.Errorf("cannot verify all namespace function callers")
	}
	if cppSource(protocol.FilePath(def.URI)) {
		cField := target.c != nil && slices.ContainsFunc(target.outline, func(s symbol) bool { return s.kind == 8 && s.span == def.Range })
		if cppMemberDeclaration([]byte(text), offset, cField) {
			return "", protocol.Range{}, nil, fmt.Errorf("cannot verify all C++ member uses and overrides")
		}
	}
	if NeedsNamespace(protocol.FilePath(def.URI)) && !safeNamespaceTarget(target, def.Range, text, offset) {
		var safe bool
		if target.cs != nil {
			defs, safe = idx.csRenameGroup(ctx, def)
		}
		if !safe {
			return "", protocol.Range{}, nil, fmt.Errorf("cannot verify all calls to an instance, extension or interface member")
		}
	}
	if uri != def.URI {
		text, err = read(uri)
		if err != nil {
			return "", protocol.Range{}, nil, err
		}
	}
	spelling, span, selectedOffset, err := renameToken(&protocol.IdentifierCursor{Text: text}, f.lang, selected.span)
	if err != nil || spelling != name || !span.Contains(at) || ExportRenameOnly(f.lang) && quotedExport(f.lang, text, selectedOffset) {
		return "", protocol.Range{}, nil, fmt.Errorf("select the original identifier, not an alias or qualifier")
	}
	if newName == "" {
		return name, span, nil, nil
	}
	if newName == name {
		return name, span, []protocol.Location{{URI: uri, Range: span}}, nil
	}
	if Family(protocol.FilePath(def.URI)) == "native" {
		defs, err = idx.nativeRenameGroup(ctx, def, name, newName, read)
		if err != nil {
			return "", protocol.Range{}, nil, err
		}
	}
	if target.dart != nil {
		if !idx.safeDartRename(ctx, target, def.Range, name, newName) {
			return "", protocol.Range{}, nil, fmt.Errorf("cannot verify every Dart receiver and override")
		}
		defs = idx.dartRenameGroup(def)
	}
	plan := renamePlan{old: name, next: newName, defs: defs}
	if err := plan.verify(ctx, idx, read); err != nil {
		return "", protocol.Range{}, nil, err
	}
	return name, span, plan.sites, nil
}

// Reject overloads and duplicate namespace declarations even when a local
// lookup by source position would pick one of them.
func (idx *Index) checkDeclaration(f *file, span protocol.Range, name string) error {
	if f.anonymousDefault(span) {
		return fmt.Errorf("an anonymous default export has no editable name")
	}
	if f.py != nil {
		if f.py.fieldName(span) != "" {
			return fmt.Errorf("cannot verify dynamic references to a Python class member")
		}
		if list := f.py.all; list != nil && (list.names == nil || list.names[name] || len(list.sources) != 0) && f.exports[name].span == span {
			return fmt.Errorf("cannot safely rename names listed in __all__")
		}
	}
	for _, sym := range f.outline {
		if sym.span != span {
			continue
		}
		key := sym.name
		if f.lang == "rust" && strings.HasSuffix(key, "!") {
			key = macroKey + name
		}
		if t := f.exports[key]; t.module == ambiguous {
			return fmt.Errorf("ambiguous declaration of %q", name)
		}
		if f.lang == "php" || f.lang == "csharp" {
			if _, ok := idx.memberAt(f, idx.root(f.dir), key, protocol.Location{}); !ok {
				return fmt.Errorf("ambiguous namespace member %q", key)
			}
		}
		for _, other := range f.outline {
			if other.name == sym.name && other.span != sym.span && (f.lang != "shellscript" || other.kind == sym.kind) {
				return fmt.Errorf("multiple declarations of %q in %s", name, f.uri)
			}
		}
		break
	}
	return nil
}

// References may cover a qualified import path, a PHP variable including
// its sigil, or a PHPDoc type link. Edits always address the identifier only.
func renameToken(c *protocol.IdentifierCursor, lang string, span protocol.Range) (string, protocol.Range, int, error) {
	raw, start, ok := c.Read(span)
	if !ok {
		return "", span, 0, fmt.Errorf("invalid identifier range")
	}
	prefix := ""
	switch lang {
	case "php":
		line := c.Text[strings.LastIndexByte(c.Text[:start], '\n')+1 : start]
		if docType.MatchString(line) {
			return "", span, 0, nil
		}
		if strings.HasPrefix(raw, "$") {
			prefix = "$"
		} else {
			prefix = raw[:strings.LastIndexByte(raw, '\\')+1]
		}
	case "csharp":
		prefix = raw[:strings.LastIndexByte(raw, '.')+1]
	}
	span.Start.Character += uint32(len(utf16.Encode([]rune(prefix))))
	return raw[len(prefix):], span, start + len(prefix), nil
}

type renamePlan struct {
	overload  bool // Other overloads retain the original name in this scope.
	old, next string
	defs      []protocol.Location
	after     []protocol.Location
	sites     []protocol.Location
	expected  []protocol.Location
}

// Compare the complete reference set after re-binding proposed edits. A lost
// reference means the new name is shadowed. An additional one means the rename
// would capture an existing use, including an originally unresolved use.
func (p *renamePlan) verify(ctx context.Context, idx *Index, read func(string) (string, error)) error {
	refs := slices.Compact(idx.referencesTo(ctx, p.defs[0].URI, p.defs, true, false))
	if err := p.checkExportUses(ctx, idx, read, refs); err != nil {
		return err
	}
	return p.verifyRefs(ctx, idx, read, refs)
}

func (p *renamePlan) verifyRefs(ctx context.Context, idx *Index, read func(string) (string, error), refs []protocol.Location) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, def := range p.defs {
		if !slices.Contains(refs, def) {
			return fmt.Errorf("missing declaration in reference set")
		}
	}
	next := New(idx.roots...)
	next.crates, next.manifestKnown = idx.crates, idx.manifestKnown
	next.dartPackages = idx.dartPackages
	next.native, next.compilations = idx.native, idx.compilations
	path := protocol.FilePath(p.defs[0].URI)
	related := idx.RelatedFiles(path)
	native := Family(path) == "native"
	for candidate, f := range idx.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if related(candidate) || native && f.lang == "cmake" {
			next.Attach(DiskFile{f})
		}
	}
	for len(refs) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := 1
		for end < len(refs) && refs[end].URI == refs[0].URI {
			end++
		}
		text, err := read(refs[0].URI)
		if err != nil {
			return err
		}
		if err := p.stage(ctx, next, refs[:end], text); err != nil {
			return err
		}
		refs = refs[end:]
	}
	if len(p.after) != len(p.defs) {
		return fmt.Errorf("missing verified declaration")
	}
	for _, def := range p.after {
		if err := next.checkDeclaration(next.files[protocol.FilePath(def.URI)], def.Range, p.next); err != nil {
			return err
		}
		file := next.files[protocol.FilePath(def.URI)]
		if ExportRenameOnly(file.lang) && file.renameExport(def.Range, p.next) == "" {
			return fmt.Errorf("renaming %q changes export visibility", p.old)
		}
		if !slices.Equal(next.Definition(def.URI, def.Range.Start), []protocol.Location{def}) {
			return fmt.Errorf("renaming %q changes its declaration", p.old)
		}
	}
	if Family(path) == "csharp" {
		f := next.files[protocol.FilePath(p.after[0].URI)]
		if m := f.csMethodAt(p.after[0].Range); m != nil && !m.static {
			group, safe := next.csRenameGroup(ctx, p.after[0])
			if !safe || len(group) != len(p.after) || slices.ContainsFunc(group, func(l protocol.Location) bool { return !slices.Contains(p.after, l) }) {
				return fmt.Errorf("renaming %q changes interface membership", p.old)
			}
		}
	}
	got := slices.Compact(next.referencesTo(ctx, p.after[0].URI, p.after, true, false))
	if err := ctx.Err(); err != nil {
		return err
	}
	if !slices.Equal(got, p.expected) {
		return fmt.Errorf("renaming %q to %q changes symbol bindings", p.old, p.next)
	}
	return nil
}

func (p *renamePlan) stage(ctx context.Context, idx *Index, refs []protocol.Location, text string) error {
	uri := refs[0].URI
	f := idx.files[protocol.FilePath(uri)]
	if f == nil || f.partial {
		return fmt.Errorf("incomplete references in %s", uri)
	}
	var proposed strings.Builder
	last := 0
	var line uint32
	delta := 0
	width := len(utf16.Encode([]rune(p.next))) - len(utf16.Encode([]rune(p.old)))
	c := protocol.IdentifierCursor{Text: text}
	guard := &renameGuard{old: p.old, name: p.next, edited: map[protocol.Position]bool{}, changed: map[*scope]string{}}
	if p.overload {
		guard.old = ""
	}
	for i, ref := range refs {
		if i%128 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		name, span, start, err := renameToken(&c, f.lang, ref.Range)
		if err != nil {
			return fmt.Errorf("%s: %w", uri, err)
		}
		if name == "" {
			continue // documentation link
		}
		if span.Start.Line != line {
			line, delta = span.Start.Line, 0
		}
		shifted := ref
		shifted.Range.Start.Character = uint32(int(ref.Range.Start.Character) + delta)
		if name == p.old {
			guard.edited[shifted.Range.Start] = true
			proposed.WriteString(text[last:start])
			proposed.WriteString(p.next)
			last = start + len(p.old)
			delta += width
			p.sites = append(p.sites, protocol.Location{URI: uri, Range: span})
		}
		shifted.Range.End.Character = uint32(int(ref.Range.End.Character) + delta)
		p.expected = append(p.expected, shifted)
		if slices.Contains(p.defs, ref) {
			p.after = append(p.after, shifted)
		}
	}
	if last == 0 {
		return nil // local aliases only
	}
	proposed.WriteString(text[last:])
	idx.guard = guard
	if err := idx.Update(uri, []byte(proposed.String())); err != nil {
		return err
	}
	idx.guard = nil
	if guard.duplicate || idx.Partial(uri) {
		return fmt.Errorf("rename conflicts with a declaration or syntax in %s", uri)
	}
	return nil
}

// Two declarations in the same scope can each retain a self-reference even
// after one hides the other. Detect this before the parser overwrites its map.
// Only the disposable rename index supplies a guard.
type renameGuard struct {
	old, name string
	edited    map[protocol.Position]bool
	changed   map[*scope]string
	duplicate bool
}

func (b *builder) declareBinding(s *scope, key string, at protocol.Range, target binding) {
	if b.guard != nil {
		b.guard.check(s, key, at.Start)
	}
	s.put(key, target)
}

func (g *renameGuard) check(s *scope, key string, at protocol.Position) {
	// Shell variables and Rust macros have their own namespaces. A
	// surviving declaration of the old name in the same scope indicates
	// that the original binding was ambiguous (e.g. a repeated Rust let).
	for _, prefix := range []string{"", "$", macroKey} {
		if key != prefix+g.name && key != prefix+g.old {
			continue
		}
		if previous, changed := g.changed[s]; changed && previous == prefix {
			g.duplicate = true
		}
		if g.edited[at] {
			_, before := s.names[prefix+g.old]
			_, after := s.names[prefix+g.name]
			g.duplicate = g.duplicate || before || after
			g.changed[s] = prefix
		}
	}
}
