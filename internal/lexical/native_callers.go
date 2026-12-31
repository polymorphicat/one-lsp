package lexical

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// NativeCallerKey returns a necessary spelling for references to the
// declaration. Includes themselves have no spelling shared by all callers:
// two translation units can include the same file with different paths.
// A target without an exported key can only have local references.
func (idx *Index) NativeCallerKey(path string, at protocol.Position) (target, key string) {
	f := idx.files[path]
	if f == nil {
		return "", ""
	}
	hits := idx.Definition(f.uri, at)
	if len(hits) == 0 || hits[0].Range == (protocol.Range{}) {
		return "", ""
	}
	target = protocol.FilePath(hits[0].URI)
	dst := idx.files[target]
	if dst.lang == "cmake" {
		for name, t := range dst.exports {
			if t.span == hits[0].Range {
				return target, name
			}
		}
	} else {
		for _, sym := range dst.outline {
			if sym.span == hits[0].Range {
				return target, lookupName(dst.lang, sym.name)
			}
		}
	}
	return target, ""
}

// NativeCallerFilter uses the same qualified spellings as nativeReferences.
// CMake command names are case insensitive, variables are case sensitive.
func NativeCallerFilter(path, key string) func(string, []byte) bool {
	cmd := false
	if Language(path) == "cmake" {
		cmd = strings.HasPrefix(key, "cmd:")
		key = strings.TrimPrefix(strings.TrimPrefix(key, "var:"), "cmd:")
	}
	if pos := strings.LastIndex(key, "::"); !cmd && pos >= 0 {
		key = key[pos+2:]
	}
	name := []byte(key)
	return func(_ string, data []byte) bool {
		if cmd {
			data = bytes.ToLower(data)
		}
		return bytes.Contains(data, name)
	}
}

// NativeMayRefer checks current bindings, including unsaved files. Only
// unresolved includes can reach another file in these language families.
func (idx *Index) NativeMayRefer(path, key string) bool {
	if f := idx.files[path]; f != nil {
		if f.c != nil && f.c.heads[key].body {
			return true
		}
		for _, r := range f.refs {
			t := r.target
			if t.module == included && nativeNameMatches(t.name, key) {
				return true
			}
		}
	}
	return false
}

func nativeNameMatches(use, key string) bool {
	// The caller can omit any common namespace prefix. Matching the leaf
	// is a candidate filter. The include resolver still verifies identity.
	if i := strings.LastIndex(key, "::"); i >= 0 {
		key = key[i+2:]
	}
	prefix, ok := strings.CutSuffix(use, key)
	return ok && (prefix == "" || strings.HasSuffix(prefix, "::") || strings.HasSuffix(prefix, "."))
}

// HeaderIncludes reports a superset of literal include basenames. Both
// native grammars tokenize "#[ \t]*include". A comment or disabled branch
// can add a harmless edge. If a directive is not a plain literal, retain
// the header and let the parser handle it instead.
func HeaderIncludes(path string, data []byte, add func(string)) bool {
	if literalIncludes(data, add) {
		return true
	}
	// Prose such as "put #include here" also trips the literal scanner.
	// Use the normal grammar for these ambiguous small files. The scratch
	// index owns no project bindings and does not retain the input buffer.
	if len(data) > 128<<10 {
		return false
	}
	idx := New()
	if err := idx.Update(protocol.FileURI(path), data); err != nil {
		return false
	}
	return idx.NativeHeaderIncludes(path, "", add)
}

// NativeHeaderIncludes uses live declarations and edges for already loaded
// headers, including unsaved buffers. A possible direct declaration must
// be retained, even when it has no imports.
func (idx *Index) NativeHeaderIncludes(path, leaf string, add func(string)) bool {
	f := idx.files[path]
	if f == nil {
		return false
	}
	for name := range f.exports {
		if nativeNameMatches(name, leaf) {
			return false
		}
	}
	for _, spec := range f.imports {
		if strings.HasPrefix(spec, "<") {
			spec = strings.TrimSuffix(spec[1:], ">")
		}
		add(filepath.Base(filepath.Clean(spec)))
	}
	return true
}

func literalIncludes(data []byte, add func(string)) bool {
	for {
		i := bytes.IndexByte(data, '#')
		if i < 0 {
			return true
		}
		data = data[i+1:]
		rest, ok := bytes.CutPrefix(bytes.TrimLeft(data, " \t"), []byte("include"))
		if !ok {
			continue
		}
		rest = bytes.TrimLeft(rest, " \t")
		if len(rest) == 0 || (rest[0] != '"' && rest[0] != '<') {
			return false
		}
		end := byte('"')
		if rest[0] == '<' {
			end = '>'
		}
		name, _, ok := bytes.Cut(rest[1:], []byte{end})
		if !ok || len(name) == 0 || bytes.ContainsAny(name, "\\\r\n") {
			return false
		}
		add(filepath.Base(filepath.Clean(string(name))))
	}
}

// A namespace wrapper can come from any header reachable from the
// declaration. Neither its opening nor its closing macro needs the name of
// the exported symbol, so keep this declaration's entire include closure.
func (idx *Index) NativeNamespaceDependencies(path, leaf string) bool {
	f := idx.files[path]
	if f == nil || f.nativeDirectives == nil || len(f.nativeEvents) == 0 {
		return false
	}
	for _, event := range f.nativeEvents {
		if event.value == "" {
			for name := range f.exports {
				if nativeNameMatches(name, leaf) {
					return true
				}
			}
			break
		}
	}
	return false
}
