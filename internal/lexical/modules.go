package lexical

import (
	"iter"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Resolve using this session's root and manifest. A cached file never stores
// a resolved path, which can change after relocation, edits or deletion.
func (idx *Index) root(dir string) string {
	best := ""
	for _, root := range idx.roots {
		if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

// RelatedFiles limits namespace searches and reverse lookups to the same
// language family and the same (most specific) workspace root.
func (idx *Index) RelatedFiles(path string) func(string) bool {
	family := Family(path)
	root := idx.root(filepath.Dir(path))
	return func(candidate string) bool {
		if candidate == path {
			return true
		}
		return family == Family(candidate) && (len(idx.roots) == 0 || (root != "" && idx.root(filepath.Dir(candidate)) == root))
	}
}

func (idx *Index) modulePath(f *file, spec string, known func(string) bool) string {
	var hint bool
	if f.lang == "shellscript" {
		spec, hint = strings.CutPrefix(spec, shellCheckSource)
	}
	if spec == "" || strings.ContainsRune(spec, 0) || filepath.IsAbs(spec) {
		return ""
	}
	root := idx.root(f.dir)
	family := Family(protocol.FilePath(f.uri))
	check := func(path string) bool {
		return Family(path) == family && known(path) && (len(idx.roots) == 0 || (root != "" && idx.root(filepath.Dir(path)) == root))
	}
	if root == "" {
		root = f.dir
	}
	first := func(bases []string, suffixes ...string) string {
		for _, base := range bases {
			for _, suffix := range suffixes {
				path := filepath.Clean(base + suffix)
				if check(path) {
					return path
				}
			}
		}
		return ""
	}
	local := filepath.Join(f.dir, filepath.FromSlash(spec))
	switch f.lang {
	case "zig":
		if strings.HasSuffix(spec, ".zig") && check(local) {
			return local
		}
		return ""
	case "lua":
		return luaPath(root, f.dir, spec, check)
	case "dart":
		if path := idx.dartPath(f.dir, root, spec); path != "" && check(path) {
			return path
		}
	case "javascript", "typescript":
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
			return ""
		}
		return ecmaPath(local, f.lang, check)
	case "python":
		if strings.ContainsAny(spec, "/\\") {
			return ""
		}
		dirs := []string{root, filepath.Join(root, "src"), f.dir}
		if strings.HasPrefix(spec, ".") {
			dir := f.dir
			spec = spec[1:]
			for strings.HasPrefix(spec, ".") {
				dir = filepath.Dir(dir)
				spec = spec[1:]
			}
			dirs = []string{dir}
		}
		var bases []string
		for _, dir := range dirs {
			base := filepath.Join(dir, strings.ReplaceAll(spec, ".", "/"))
			if spec != "" {
				bases = append(bases, base)
			}
			bases = append(bases, filepath.Join(base, "__init__"))
		}
		return first(bases, ".py", ".pyi")
	case "cmake":
		return first([]string{local}, "", ".cmake")
	case "c", "cpp":
		name := spec
		if strings.HasPrefix(name, "<") {
			name = strings.TrimSuffix(name[1:], ">")
			if !filepath.IsLocal(name) {
				return ""
			}
		} else if check(local) {
			return local
		}
		if flags := idx.flagsFor(protocol.FilePath(f.uri)); flags != nil && (flags.uncertainDirs || len(flags.dirs) > 0) {
			return flags.configuredInclude(root, name, check)
		}
		for _, dir := range idx.headerDirs(f, root) {
			if path := filepath.Join(dir, name); check(path) {
				return path
			}
		}
		return first([]string{filepath.Join(root, "include", name), filepath.Join(root, name)}, "")
	case "rust":
		dir := f.dir
		switch base := filepath.Base(protocol.FilePath(f.uri)); base {
		case "main.rs", "lib.rs", "mod.rs":
		default:
			dir = filepath.Join(dir, strings.TrimSuffix(base, ".rs"))
		}
		parts := strings.Split(spec, "::")
		if src := idx.cargoPath(f.dir, parts[0]); src != "" {
			if len(parts) == 1 {
				return first([]string{filepath.Join(src, "lib")}, ".rs")
			}
			dir = src
			parts = parts[1:]
		}
		for len(parts) > 0 {
			switch parts[0] {
			case "crate":
				dir = root
				for d := f.dir; ; d = filepath.Dir(d) {
					if filepath.Base(d) == "src" || check(filepath.Join(d, "lib.rs")) || check(filepath.Join(d, "main.rs")) {
						dir = d
						break
					}
					if d == root || d == filepath.Dir(d) {
						break
					}
				}
			case "super":
				dir = filepath.Dir(dir)
			case "self":
			default:
				base := filepath.Join(dir, filepath.Join(parts...))
				return first([]string{base, filepath.Join(base, "mod")}, ".rs")
			}
			parts = parts[1:]
		}
		return first([]string{filepath.Join(dir, "mod"), filepath.Join(dir, "lib"), filepath.Join(dir, "main")}, ".rs")
	case "shellscript":
		if hint {
			return first([]string{filepath.Join(root, filepath.FromSlash(spec)), local}, "")
		}
		return first([]string{local}, "")
	case "php":
		return first([]string{local}, "")
	}
	return ""
}

func ecmaPath(name, lang string, known func(string) bool) string {
	ext := filepath.Ext(name)
	if lang == "javascript" && Language(name) == "javascript" && known(name) {
		return name
	}
	switch ext {
	case ".ts", ".tsx", ".mts", ".cts":
		if known(name) {
			return name
		}
		return ""
	case ".mjs", ".cjs", ".js", ".jsx":
		suffixes := []string{".ts", ".tsx", ".d.ts"}
		if ext == ".mjs" {
			suffixes = []string{".mts", ".d.mts"}
		} else if ext == ".cjs" {
			suffixes = []string{".cts", ".d.cts"}
		}
		base := strings.TrimSuffix(name, ext)
		for _, suffix := range suffixes {
			if known(base + suffix) {
				return base + suffix
			}
		}
		if known(name) {
			return name
		}
		return ""
	}
	ts := []string{".ts", ".tsx", ".mts", ".cts", ".d.ts"}
	js := []string{".js", ".jsx", ".mjs", ".cjs"}
	extensions := append(ts, js...)
	if lang == "javascript" {
		extensions = append(js, ts...)
	}
	for _, base := range []string{name, filepath.Join(name, "index")} {
		for _, ext := range extensions {
			if known(base + ext) {
				return base + ext
			}
		}
	}
	return ""
}

func (idx *Index) imported(f *file, spec string) *file {
	switch f.lang {
	case "typescript", "javascript", "rust", "python", "shellscript", "dart", "lua", "zig", "c", "cpp":
		return idx.files[idx.modulePath(f, spec, idx.knownModule)]
	}
	return idx.files[idx.modulePath(f, spec, func(path string) bool { return idx.files[path] != nil })]
}

func (idx *Index) resolve(f *file, r ref) protocol.Location {
	return idx.resolveWith(f, r, idx.imported)
}

func (idx *Index) resolveWith(f *file, r ref, imported func(*file, string) *file) protocol.Location {
	t := r.target
	if f.py != nil {
		q := pyLookup{imported: imported, budget: pyQueryBudget}
		return q.target(f, t)
	}
	for depth := 0; depth < 64; depth++ {
		switch t.module {
		case "":
			return protocol.Location{URI: f.uri, Range: t.span}
		case ambiguous:
			return protocol.Location{}
		case zigMember:
			return zigResolve(f, t.name, imported).location()
		case dartName:
			return newDartLookup(imported).resolve(f, t).location()
		case included:
			return idx.included(f, t.name, t.span.Start)
		case qualified:
			if f.cs != nil {
				return idx.csDefinition(f, r)
			}
			if f.php != nil {
				return idx.phpTarget(f, t.name)
			}
			return idx.lookup(f, t.name)
		}
		if f.lang == "rust" && strings.HasPrefix(t.module, macroUse) {
			for _, spec := range strings.Split(strings.TrimPrefix(t.module, macroUse), "\x00") {
				if dep := imported(f, spec); dep != nil {
					if def, ok := dep.exports[t.name]; ok {
						if def.module != "" {
							return protocol.Location{}
						}
						return protocol.Location{URI: dep.uri, Range: def.span}
					}
				}
			}
			return protocol.Location{}
		}
		dep := imported(f, t.module)
		if dep == nil {
			break
		}
		// Error recovery can lose CommonJS export replacement and shadowing.
		// Allow module path navigation, but do not guess a named binding.
		if t.name != "" && t.name != "*" && (f.lang == "javascript" && f.partial || dep.lang == "javascript" && dep.partial) {
			return protocol.Location{}
		}
		if f.dart != nil && t.name != "" {
			return newDartLookup(imported).lookup(dep, "", t.name, true).location()
		}
		if t.name == jsDefaultImport || t.name == "default" && f.lang == "typescript" {
			t.name = "default"
			if _, ok := dep.exports[t.name]; !ok && dep.lang == "javascript" {
				t.name = commonDefault
			}
		}
		if t.name == "" || t.name == "*" {
			return protocol.Location{URI: dep.uri}
		}
		var ok bool
		if f.lang == "rust" {
			if _, exists := dep.exports[t.name]; !exists {
				if _, macro := dep.exports[macroKey+t.name]; macro {
					t.name = macroKey + t.name
				}
			}
		}
		if f.lang == "lua" {
			t, ok = luaExport(dep, t.name)
		} else {
			t, ok = dep.exports[t.name]
		}
		if !ok {
			break
		}
		f = dep
	}
	return protocol.Location{}
}

// Unqualified C/C++, PHP and shell names can come only from reachable includes.
// Two different declarations are ambiguous. Cycles do not imply ownership.
func (idx *Index) included(start *file, name string, at protocol.Position) protocol.Location {
	var match protocol.Location
	for dep := range idx.includesAt(start, at) {
		if t, ok := dep.exports[name]; ok {
			if dep.php != nil && !dep.php.function(t.span) {
				continue
			}
			if match.URI != "" || t.module != "" {
				return protocol.Location{}
			}
			match = protocol.Location{URI: dep.uri, Range: t.span}
		}
	}
	if match.URI == "" && start.lang == "shellscript" && !strings.HasPrefix(name, "$") {
		if t, ok := start.exports[name]; ok && t.module == "" && protocol.Compare(t.span.Start, at) < 0 &&
			!slices.Contains(start.visibleShellSources(at, true), shellUnknownSource) {
			return protocol.Location{URI: start.uri, Range: t.span}
		}
	}
	return match
}

func (idx *Index) includes(start *file) iter.Seq[*file] {
	return idx.includesAt(start, protocol.Position{})
}

func (idx *Index) includesAt(start *file, at protocol.Position) iter.Seq[*file] {
	return func(yield func(*file) bool) {
		seen := map[*file]bool{start: true}
		queue := []*file{start}
		for len(queue) > 0 {
			f := queue[0]
			queue = queue[1:]
			specs := f.imports
			if f.lang == "shellscript" {
				specs = f.visibleShellSources(at, f == start)
			}
			for _, spec := range specs {
				dep := idx.imported(f, spec)
				// A completion may start on an unsaved revision of this URI.
				if dep == nil || seen[dep] || dep.uri == start.uri {
					continue
				}
				seen[dep] = true
				if !yield(dep) {
					return
				}
				queue = append(queue, dep)
			}
		}
	}
}

// Lua module returns are private to the import graph. Only explicit globals
// participate in the workspace namespace.
func (f *file) namespaceKeys() iter.Seq[string] {
	return func(yield func(string) bool) {
		if f.lang != "php" && f.lang != "csharp" && f.lang != "lua" {
			return
		}
		for key := range f.exports {
			if f.lang == "lua" && !strings.HasPrefix(key, luaGlobal) {
				continue
			}
			if !yield(f.namespaceKey(key)) {
				return
			}
		}
	}
}

// PHP classes and methods can collide across different casing. Fold the
// candidate key only. An unverified spelling never authorizes a rename.
func (f *file) namespaceKey(key string) string {
	if f.php != nil {
		return strings.ToLower(key)
	}
	return key
}

func (idx *Index) memberAt(f *file, root, key string, found protocol.Location) (protocol.Location, bool) {
	for _, dep := range idx.qualified[f.namespaceKey(key)] {
		if dep.lang != f.lang || idx.root(dep.dir) != root {
			continue
		}
		t, exact := dep.exports[key]
		if !exact || (f.php != nil && found.URI != "") {
			return protocol.Location{}, false
		}
		loc := protocol.Location{URI: dep.uri, Range: t.span}
		if t.module != "" || (found.URI != "" && found != loc) {
			return protocol.Location{}, false
		}
		found = loc
	}
	return found, true
}

func (idx *Index) lookup(f *file, name string) protocol.Location {
	var found protocol.Location
	root := idx.root(f.dir)
	if root == "" && len(idx.roots) > 0 {
		return protocol.Location{}
	}
	if owner, suffix, ok := strings.Cut(name, "\x00."); ok {
		if loc, unique := idx.memberAt(f, root, owner+"."+suffix, found); !unique || loc.URI != "" {
			return loc
		}
		name = suffix
	}
	if f.cs != nil && f.cs.namespace != "" && f.cs.namespace != ambiguous {
		if loc, done := idx.csNamespaceMember(f, root, name); done {
			return loc
		}
	}
	if f.lang == "lua" {
		loc, _ := idx.memberAt(f, root, luaGlobal+name, protocol.Location{})
		return loc
	}
	for _, space := range f.spaces {
		var unique bool
		found, unique = idx.memberAt(f, root, space+name, found)
		if !unique {
			return protocol.Location{}
		}
	}
	return found
}
