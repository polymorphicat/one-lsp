package lexical

import (
	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

func cacheProblems(partial bool, lang string) bool {
	switch lang {
	case "rust", "shellscript", "dart", "lua", "zig":
		return true
	}
	return partial
}

func writeSymbols(e *indexcache.Encoder, items []symbol) {
	e.Count(len(items))
	for _, sym := range items {
		e.Text(sym.name)
		e.Int(sym.kind)
		e.Range(sym.span)
	}
}

func readSymbols(d *indexcache.Decoder) []symbol {
	items := make([]symbol, d.Count(6))
	for i := range items {
		items[i] = symbol{d.Text(), d.Int(), d.Range()}
	}
	return items
}

func cacheMembers(lang string) bool {
	switch lang {
	case "typescript", "javascript", "rust", "ruby", "swift", "sql", "powershell", "perl", "elixir", "julia":
		return true
	}
	return false
}

// Only source-local spans and import specifiers are serialized. On restore,
// install binds this file to the current workspace and directory.
func (idx *Index) Save(uri string, cache *indexcache.Cache, key indexcache.Key) {
	f := idx.files[protocol.FilePath(uri)]
	if f == nil {
		return
	}
	cache.Save(key, func(e *indexcache.Encoder) {
		write := func(b binding) {
			e.Range(b.span)
			e.Text(b.module)
			e.Text(b.name)
		}
		if f.c != nil {
			f.c.save(e)
		}
		if f.cs != nil {
			f.cs.save(e)
		}
		if f.dart != nil {
			f.dart.save(e, write)
		}
		if f.py != nil {
			f.py.save(e, write)
		}
		if f.php != nil {
			f.php.save(e)
		}
		if f.zig != nil {
			f.zig.save(e)
		}
		if f.lua != nil {
			f.lua.save(e, write)
		}
		e.Bool(f.partial)
		if cacheProblems(f.partial, f.lang) {
			f.problems.Save(e)
		}
		if f.lang == "c" || f.lang == "cpp" {
			f.nativeDirectives.save(e)
		}
		e.Strings(f.imports)
		if f.lang == "typescript" || f.lang == "javascript" {
			e.Bool(f.ecma != nil)
			if f.ecma != nil {
				e.Strings(f.ecma.stars)
				e.Range(f.ecma.statement)
				e.Range(f.ecma.arrow)
				if f.lang == "javascript" {
					e.Count(len(f.ecma.keys))
					for _, span := range f.ecma.keys {
						e.Range(span)
					}
					e.Count(len(f.ecma.properties))
					for name, span := range f.ecma.properties {
						e.Text(name)
						e.Range(span)
					}
				}
			}
		}
		if f.lang == "cmake" {
			e.Strings(f.includeDirs)
		}
		e.Strings(f.spaces)
		writeSymbols(e, f.outline)
		if cacheMembers(f.lang) {
			e.Count(len(f.members))
			for _, group := range f.members {
				e.Text(group.container)
				writeSymbols(e, group.items)
			}
		}
		e.Count(len(f.exports))
		for name, b := range f.exports {
			e.Text(name)
			write(b)
		}
		e.Count(len(f.refs))
		for _, r := range f.refs {
			e.Range(r.span)
			write(r.target)
		}
	})
}

func (idx *Index) Restore(uri string, cache *indexcache.Cache, key indexcache.Key) bool {
	var f file
	if !cache.Load(indexcache.Source, key, func(d *indexcache.Decoder) {
		read := func() binding {
			return binding{span: d.Range(), module: d.Text(), name: d.Text()}
		}
		if Language(protocol.FilePath(uri)) == "c" {
			f.c = restoreC(d)
		}
		if Language(protocol.FilePath(uri)) == "csharp" {
			f.cs = restoreCSharp(d)
		}
		if Language(protocol.FilePath(uri)) == "dart" {
			f.dart = restoreDart(d, read)
		}
		if Language(protocol.FilePath(uri)) == "python" {
			f.py = restorePython(d, read)
		}
		if Language(protocol.FilePath(uri)) == "php" {
			f.php = restorePHP(d)
		}
		if Language(protocol.FilePath(uri)) == "zig" {
			f.zig = restoreZig(d)
		}
		if Language(protocol.FilePath(uri)) == "lua" {
			f.lua = restoreLua(d, read)
		}
		f.partial = d.Bool()
		if cacheProblems(f.partial, Language(protocol.FilePath(uri))) {
			f.problems.Restore(d)
		}
		if lang := Language(protocol.FilePath(uri)); lang == "c" || lang == "cpp" {
			f.nativeDirectives = restoreNativeDirectives(d)
		}
		f.imports = d.Strings()
		if Family(protocol.FilePath(uri)) == "ecma" && d.Bool() {
			f.ecma = &ecmaExports{stars: d.Strings(), statement: d.Range(), arrow: d.Range()}
			if Language(protocol.FilePath(uri)) == "javascript" {
				for range d.Count(4) {
					f.ecma.keys = append(f.ecma.keys, d.Range())
				}
				for range d.Count(5) {
					if f.ecma.properties == nil {
						f.ecma.properties = make(map[string]protocol.Range)
					}
					f.ecma.properties[d.Text()] = d.Range()
				}
			}
		}
		if Language(protocol.FilePath(uri)) == "cmake" {
			f.includeDirs = d.Strings()
		}
		f.spaces = d.Strings()
		f.outline = readSymbols(d)
		if cacheMembers(Language(protocol.FilePath(uri))) {
			f.members = make([]memberGroup, d.Count(2))
			for i := range f.members {
				f.members[i] = memberGroup{container: d.Text(), items: readSymbols(d)}
			}
		}
		f.exports = make(map[string]binding)
		for range d.Count(7) {
			name := d.Text()
			f.exports[name] = read()
		}
		f.refs = make([]ref, d.Count(10))
		for i := range f.refs {
			f.refs[i] = ref{span: d.Range(), target: read()}
		}
	}) {
		return false
	}
	idx.install(uri, &f)
	return true
}
