package lexical

import (
	"iter"
	"path/filepath"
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

func (idx *Index) relatedRoot(root, dir string, script bool) bool {
	if len(idx.roots) == 0 {
		return true
	}
	if root == "" {
		return false
	}
	destination := idx.root(dir)
	return root == destination || script && idx.scriptRoots && destination != ""
}

// RelatedFiles bounds candidate searches. A candidate still has to resolve
// to the exact declaration, including when following a relative import
// between explicitly registered ECMAScript workspaces.
func (idx *Index) RelatedFiles(path string) func(string) bool {
	family := Family(path)
	root := idx.root(filepath.Dir(path))
	return func(candidate string) bool {
		if candidate == path {
			return true
		}
		return family == Family(candidate) && idx.relatedRoot(root, filepath.Dir(candidate), family == "ecma")
	}
}

func (idx *Index) modulePath(f *file, spec string, known func(string) bool) string {
	return idx.modulePathWithLoader(f, spec, known, nil)
}

func (idx *Index) modulePathWithLoader(f *file, spec string, known func(string) bool, load func(string)) string {
	var hint bool
	if f.lang == "shellscript" {
		spec, hint = strings.CutPrefix(spec, shellCheckSource)
	}
	if spec == "" || strings.ContainsRune(spec, 0) || filepath.IsAbs(spec) {
		return ""
	}
	owner := idx.root(f.dir)
	family := Family(protocol.FilePath(f.uri))
	check := func(path string) bool {
		return Family(path) == family && known(path) && idx.relatedRoot(owner, filepath.Dir(path), family == "ecma")
	}
	root := owner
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
	case "r":
		return rSourcePath(root, local, spec, check)
	case "rust":
		return idx.rustModulePath(f, spec, root, check, load)
	case "shellscript":
		if hint {
			return first([]string{filepath.Join(root, filepath.FromSlash(spec)), local}, "")
		}
		return first([]string{local}, "")
	case "haskell":
		return haskellPath(root, f.dir, spec, check)
	case "perl":
		return perlPath(root, spec, check)
	case "php", "ruby", "powershell", "julia":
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
	case "typescript", "javascript", "rust", "python", "ruby", "r", "powershell", "perl", "haskell", "julia", "shellscript", "dart", "lua", "zig", "c", "cpp":
		return idx.files[idx.modulePath(f, spec, idx.knownModule)]
	}
	return idx.files[idx.modulePath(f, spec, func(path string) bool { return idx.files[path] != nil })]
}

func (idx *Index) resolve(f *file, r ref) protocol.Location {
	return idx.resolveWith(f, r, idx.imported)
}

func (idx *Index) resolveWith(f *file, r ref, imported func(*file, string) *file) protocol.Location {
	t := r.target
	if t.module != "" && (f.lang == "typescript" || f.lang == "javascript") {
		q := ecmaLookup{imported: imported}
		return q.resolve(f, t)
	}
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
		case psModuleCommand:
			return idx.psModuleTarget(f, t.name)
		case included:
			if f.lang == "julia" {
				return idx.juliaIncluded(f, t, imported)
			}
			if f.lang == "r" {
				return rIncluded(f, t, imported)
			}
			return idx.included(f, t.name, t.span.Start)
		case qualified:
			if f.lang == "elixir" {
				return idx.elixirDefinition(f, t.name)
			}
			if f.lang == "sql" {
				return idx.sqlTarget(f, t.name)
			}
			if f.lang == "swift" {
				return idx.swiftDefinition(f, t.name)
			}
			if f.lang == "lua" && strings.HasPrefix(t.name, luaInitialized) {
				return idx.luaInitializedMember(f, t.name, imported)
			}
			if f.lang == "lua" {
				if receiver, member, ok := luaInstalledPath(t.name); ok {
					return idx.luaInstalledMember(f, receiver, member, t.span, imported)
				}
			}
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
		if f.dart != nil && t.name != "" {
			return newDartLookup(imported).lookup(dep, "", t.name, true).location()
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
	if start.lang == "powershell" {
		return idx.powerShellIncluded(start, name, at)
	}
	if start.lang == "ruby" {
		return idx.rubyIncluded(start, name, at)
	}
	if start.lang == "shellscript" && !strings.HasPrefix(name, "$") {
		return idx.sourcedFunction(start, name, at)
	}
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
		if f.lang == "julia" {
			f.juliaIncludes(yield)
			return
		}
		if f.lang != "lua" && !usesNamespace(f.lang) {
			return
		}
		for key := range f.exports {
			if f.lang == "elixir" && strings.IndexByte(key, 0) >= 0 {
				continue
			}
			if f.lang == "sql" && strings.Contains(key, sqlColumn) {
				continue
			}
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
