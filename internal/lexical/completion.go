package lexical

import (
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Complete reconstructs only this buffer's scopes. Retaining them on every
// indexed file would keep source strings and nested scopes alive after queries.
func (idx *Index) Complete(uri, text string, at protocol.Position) []protocol.Completion {
	return idx.CompleteWithImports(uri, text, at, nil)
}

// CompleteWithImports lets a cold session load receiver declarations as needed.
// PHP asks for a class by its short name. Python asks for a module by path.
func (idx *Index) CompleteWithImports(uri, text string, at protocol.Position, load func(string)) []protocol.Completion {
	path := protocol.FilePath(uri)
	f := idx.files[path]
	prefix, end, ok := protocol.CompletionPrefix(text, at)
	if !ok || f == nil || f.lang == "cmake" {
		return nil
	}
	if f.lang == "r" || f.lang == "clojure" || f.lang == "haskell" || f.lang == "sql" {
		return idx.completeScopedNames(path, text, at, end)
	}
	if f.lang == "lua" {
		return idx.completeLua(f, text, prefix, end, at, load)
	}
	if f.lang == "csharp" {
		if items, ok := idx.completeCSharp(uri, text, at); ok {
			return items
		}
	}
	before := text[:end-len(prefix)]
	if f.php != nil {
		before = strings.TrimRight(before, " \t\r\n")
	}
	member := strings.HasSuffix(before, ".") || strings.HasSuffix(before, "::") || strings.HasSuffix(before, "->")
	if prefix == "" {
		parameter := f.lang == "shellscript" && (strings.HasSuffix(before, "$") || strings.HasSuffix(before, "${"))
		if !member && !parameter {
			return nil
		}
		// Give the parser a complete identifier after a trigger.
		placeholder := "_"
		if parameter {
			placeholder = "_x" // $_ is a special parameter in Bash.
		}
		text = text[:end] + placeholder + text[end:]
		end += len(placeholder)
	}
	if f.lang == "shellscript" && strings.HasSuffix(before, "${") {
		// Repair an unfinished parameter in the temporary parser only.
		rest, _, _ := strings.Cut(text[end:], "\n")
		if !strings.Contains(rest, "}") {
			text = text[:end] + "}" + text[end:]
		}
	}
	// PHP parses a partial static method as a constant access. Provide
	// a call to the temporary completion parser only, never to the index.
	if f.php != nil && strings.HasSuffix(before, "::") && !strings.HasPrefix(text[end:], "(") {
		text = text[:end] + "()" + text[end:]
	}
	var b *builder
	var err error
	if f.py != nil || f.php != nil || f.lang == "elixir" || f.lang == "swift" {
		b, err = idx.scanTreeAt(path, []byte(text), &at)
	} else {
		b, err = ScriptIndex{Index: idx}.scanSource(path, []byte(text))
	}
	if err != nil {
		return nil
	}
	if f.lang == "shellscript" {
		// Use this revision's source directives, even for an unsaved path change.
		b.uri, b.dir = f.uri, f.dir
		f = b.file
	}
	items := suggestions{prefix: prefix, seen: map[string]bool{}}
	if f.zig != nil && member {
		b.uri, b.dir = f.uri, f.dir
		idx.suggestZig(b.file, at, &items, load)
		return items.sorted()
	}
	if b.phpQuery != nil && (member || b.phpQuery.owner != "") {
		idx.suggestPHP(f, b, &items, load)
		return items.sorted()
	}
	if f.lang == "rust" && strings.HasSuffix(before, "::") {
		// The lightweight Rust scanner records a qualified path directly as
		// a module reference. Embedded analysis takes priority at the server.
		for _, r := range b.refs {
			if r.span.Contains(at) || r.span.End == at {
				idx.suggestModule(f, r.target.module, &items)
				return items.sorted()
			}
		}
	}
	for _, u := range b.uses {
		if !u.span.Contains(at) && (prefix == "" || u.span.End != at) {
			continue
		}
		switch {
		case f.lang == "swift" && u.name == "self":
			for name, member := range u.scope.names {
				kind := 5
				if member.name == "method" {
					kind = 2
				}
				items.add(name, "self", kind)
			}
		case f.lang == "powershell":
			idx.suggestPowerShell(f, b, u, at, &items)
		case f.lang == "elixir":
			idx.suggestElixir(f, u, &items)
		case f.lang == "perl":
			b.uri, b.dir = f.uri, f.dir
			idx.suggestPerl(b.file, u, &items)
		case f.lang == "ruby":
			b.uri, b.dir = f.uri, f.dir
			idx.suggestRuby(b.file, u, &items)
		case f.dart != nil:
			b.uri, b.dir = f.uri, f.dir
			idx.suggestDart(b, u, &items, load)
		case u.member != "" && f.py != nil:
			b.uri, b.dir = f.uri, f.dir
			idx.suggestPython(b, u, &items, load)
		case u.member != "":
			idx.suggestMembers(f, u, &items)
		case !member || f.lang == "cpp" && strings.Contains(u.name, "::"):
			idx.suggestNames(f, u, &items)
		}
		return items.sorted()
	}
	return nil
}

type suggestions struct {
	prefix string
	seen   map[string]bool
	list   []protocol.Completion
}

func (s *suggestions) add(name, origin string, kind int) {
	if !strings.HasPrefix(name, s.prefix) || name == "" || s.seen[name] || strings.ContainsAny(name, ".:\x00") {
		return
	}
	s.seen[name] = true
	s.list = append(s.list, protocol.Completion{Label: name, Detail: origin, Kind: kind})
}

func (s *suggestions) sorted() []protocol.Completion {
	slices.SortFunc(s.list, func(a, b protocol.Completion) int {
		return strings.Compare(a.Label, b.Label)
	})
	return s.list[:min(len(s.list), 128)]
}

func (idx *Index) suggestNames(f *file, u use, items *suggestions) {
	qualifier := ""
	if f.lang == "cpp" {
		if sep := strings.LastIndex(u.name, "::"); sep >= 0 {
			qualifier = u.name[:sep+2]
		}
	}
	if f.c != nil && strings.HasPrefix(u.name, cTagPrefix) {
		qualifier = u.name[:strings.IndexByte(u.name, '.')+1]
	}
	if f.lang == "shellscript" {
		idx.suggestShell(f, u, items)
		return
	}
	collect := func(names map[string]binding, origin string) {
		for name, t := range names {
			key, ok := strings.CutPrefix(name, qualifier)
			if !ok {
				continue
			}
			detail := origin
			if t.module != "" && t.module[0] != 0 {
				detail = t.module
			}
			items.add(key, detail, 1)
		}
	}
	for scope := u.scope; scope != nil; scope = scope.parent {
		collect(scope.names, "local")
	}
	switch f.lang {
	case "c", "cpp", "php":
		for dep := range idx.includes(f) {
			collect(dep.exports, dep.uri)
		}
	}
}

func (idx *Index) suggestModule(f *file, module string, items *suggestions) {
	if dep := idx.imported(f, module); dep != nil {
		for name := range dep.exports {
			items.add(name, module, 1)
		}
	}
}

func (idx *Index) suggestMembers(f *file, u use, items *suggestions) {
	if f.c != nil {
		for _, header := range (nativeLookup{Index: idx}).headers(f) {
			for key, field := range header.exports {
				if name, ok := strings.CutPrefix(key, u.name+"."); ok && field.module == "" {
					items.add(name, u.name, 5)
				}
			}
		}
		return
	}
	owner, bound := u.scope.lookup(u.name)
	if bound && (owner.name == "*" || owner.name == commonDefault) {
		idx.suggestModule(f, owner.module, items)
		return
	}
	if f.lang != "csharp" && f.lang != "php" {
		return
	}
	viaObject := f.php != nil && strings.HasPrefix(u.name, "$")
	if viaObject && owner.module == "" {
		local, ok := f.php.locals[owner.span]
		if !ok {
			return
		}
		owner = binding{module: qualified, name: local.typ}
	}
	name := u.name
	if bound {
		if owner.module != qualified {
			return
		}
		name = owner.name
	}
	decl := idx.lookup(f, name)
	declaring := idx.files[protocol.FilePath(decl.URI)]
	if declaring == nil {
		return
	}
	for class, target := range declaring.exports {
		if target.span != decl.Range {
			continue
		}
		if declaring.cs != nil {
			for _, method := range declaring.cs.methods {
				if method.owner == class && method.static && method.public {
					items.add(method.name, class, 2)
				}
			}
			return
		}
		for key, member := range declaring.exports {
			sig, ok := declaring.php.signatures[member.span]
			if !ok || !sig.public || sig.static == viaObject {
				continue
			}
			if leaf, ok := strings.CutPrefix(key, class+"."); ok {
				items.add(leaf, class, 2)
			}
		}
	}
}
