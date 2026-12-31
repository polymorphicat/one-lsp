package lexical

import (
	"bytes"
	"path/filepath"
	"strings"
)

// ECMAImportHints returns a superset of the literal relative modules recognized
// by the parser. Strings in comments can cause extra work, never a binding.
// Fall back to the parser for unusual or unfinished strings.
func (idx *Index) ECMAImportHints(path string, src []byte) ([]string, bool) {
	dir, lang := filepath.Dir(path), Language(path)
	root := idx.root(dir)
	known := func(p string) bool {
		return idx.knownModule(p) && (len(idx.roots) == 0 || root != "" && idx.root(filepath.Dir(p)) == root)
	}
	var paths []string
	ok := eachECMASpec(src, func(spec []byte) {
		base := filepath.Join(dir, filepath.FromSlash(string(spec)))
		if dep := ecmaPath(base, lang, known); dep != "" {
			paths = append(paths, dep)
		}
	})
	if !ok {
		return nil, false
	}
	return paths, true
}

// Record only the first component of the module basename. Resolving every
// import in the workspace is expensive. This key deliberately collides for
// TS / JS substitutions, declaration files, and dotted basenames. The full
// manifest and root checks run on hits only.
func AddECMAHints(hints map[string][]string, caller string, src []byte) bool {
	return eachECMASpec(src, func(spec []byte) {
		leaf := spec[bytes.LastIndexByte(spec, '/')+1:]
		if len(leaf) == 0 || bytes.Equal(leaf, []byte(".")) || bytes.Equal(leaf, []byte("..")) {
			leaf = []byte(filepath.Base(filepath.Join(filepath.Dir(caller), filepath.FromSlash(string(spec)))))
		}
		key, _, _ := bytes.Cut(leaf, []byte("."))
		list := hints[string(key)]
		if len(list) == 0 || list[len(list)-1] != caller {
			hints[string(key)] = append(list, caller)
		}
	})
}

// A directory import can also select its index file. Never mutate the stored
// slices when combining the two lists or sorting the resulting candidates.
func ECMACallers(hints map[string][]string, target string) []string {
	key, _, _ := strings.Cut(filepath.Base(target), ".")
	result := append([]string(nil), hints[key]...)
	if key == "index" {
		dir, _, _ := strings.Cut(filepath.Base(filepath.Dir(target)), ".")
		result = append(result, hints[dir]...)
	}
	return result
}

func eachECMASpec(src []byte, emit func([]byte)) bool {
	count := 0
	for len(src) > 0 {
		i := bytes.Index(src, []byte("./"))
		if i < 0 {
			break
		}
		start := i
		if start > 0 && src[start-1] == '.' {
			start--
		}
		if start > 0 && (src[start-1] == '\'' || src[start-1] == '"') {
			tail := src[start:]
			if len(tail) > 4096 {
				tail = tail[:4096]
			}
			end := bytes.IndexByte(tail, src[start-1])
			if end < 0 || count >= 4096 || bytes.ContainsAny(tail[:end], "\r\n\\") {
				return false
			}
			emit(tail[:end])
			count++
		}
		src = src[i+2:]
	}
	return true
}

// ECMAReexports follows only bindings forwarded by an export clause or by
// module.exports. Ordinary imports in loaded files are already indexed.
func (idx *Index) ECMAReexports(path string) []string {
	f := idx.files[path]
	if f == nil {
		return nil
	}
	var deps []string
	for _, b := range f.exports {
		if b.module == "" {
			continue
		}
		if dep := idx.modulePath(f, b.module, idx.knownModule); dep != "" {
			deps = append(deps, dep)
		}
	}
	return deps
}
