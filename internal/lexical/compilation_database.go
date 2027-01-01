package lexical

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/footprint"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Keep the effective flags for each translation unit, never the full JSON,
// build commands or compiler environment. Identical profiles share one value.
type compilationDatabase struct {
	units   map[string]*nativeFlags
	headers *nativeFlags
	bytes   uint64
	blocked bool
	partial bool
	digest  [sha256.Size]byte
	dir     string
}

var unknownCommand = &nativeFlags{uncertainDirs: true}

func (profile *nativeFlags) size() uint64 {
	size := footprint.Size[nativeFlags]() + footprint.Strings(profile.dirs) +
		footprint.Entries(profile.macros) + uint64(len(profile.cacheID))
	for key, value := range profile.macros {
		size += uint64(len(key) + len(value.value) + len(value.parameter))
	}
	return size
}

// A shared header has no single includer. Only choices common to all units
// apply to it. Conflicting definitions stay unknown, regardless of entry order.
func sharedHeaderFlags(profiles map[string]*nativeFlags) *nativeFlags {
	var common *nativeFlags
	for _, profile := range profiles {
		if common == nil {
			common = &nativeFlags{dirs: profile.dirs, uncertainDirs: profile.uncertainDirs, macros: maps.Clone(profile.macros)}
			continue
		}
		if profile.uncertainDirs || !slices.Equal(common.dirs, profile.dirs) {
			common.dirs, common.uncertainDirs = nil, true
		}
		for name, setting := range common.macros {
			if other, ok := profile.macros[name]; !ok || setting != other {
				delete(common.macros, name)
			}
		}
	}
	if common != nil {
		common.setCacheID()
	}
	return common
}

func readCompilationDatabase(root, dir string, data []byte) *compilationDatabase {
	db := &compilationDatabase{dir: dir, digest: sha256.Sum256(data)}
	if len(data) > 8<<20 || !db.decode(root, data) {
		db.units = nil
		db.headers = unknownCommand
		db.blocked = true
		db.bytes = 0
	}
	db.bytes += footprint.Size[compilationDatabase]() + uint64(len(dir))
	return db
}

func (db *compilationDatabase) decode(root string, data []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return false
	}
	db.units = make(map[string]*nativeFlags)
	profiles := make(map[string]*nativeFlags)
	for i := 0; dec.More(); i++ {
		var item compileCommand
		if i >= 32768 || dec.Decode(&item) != nil || item.File == "" || len(item.Directory)+len(item.File) > 8192 ||
			strings.ContainsAny(item.Directory+item.File, "\x00\r\n") {
			return false
		}
		dir := compilerPath(db.dir, item.Directory)
		path := compilerPath(dir, item.File)
		rel, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(rel) || Family(path) != "native" {
			continue
		}
		flags := item.flags(dir)
		if flags == nil {
			flags = unknownCommand
			db.partial = true
			profiles["unsupported"] = flags
		} else {
			// cacheID has a fixed length when present. Paths cannot contain NUL.
			key := flags.cacheID + "\x00" + strings.Join(flags.dirs, "\x00")
			if other := profiles[key]; other != nil {
				flags = other
			} else {
				profiles[key] = flags
				db.bytes += flags.size()
			}
		}
		if prev := db.units[path]; prev != nil {
			if prev != flags {
				db.units[path] = unknownCommand
				db.partial = true
			}
		} else {
			db.units[path] = flags
			db.bytes += uint64(len(path))
		}
		if db.bytes > 8<<20 || len(profiles) > 4096 {
			return false
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim(']') {
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		return false
	}
	db.headers = sharedHeaderFlags(profiles)
	if db.headers != nil {
		db.bytes += db.headers.size()
	}
	db.bytes += footprint.Entries(db.units)
	return db.bytes <= 8<<20
}

func (db *compilationDatabase) selectFlags(path string, fallback *nativeFlags) *nativeFlags {
	if db == nil {
		return fallback
	}
	if db.blocked {
		return unknownCommand
	}
	if flags := db.units[path]; flags != nil {
		return flags
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".h", ".hh", ".hxx", ".hpp", ".inl":
		if db.headers != nil {
			return db.headers
		}
	}
	return fallback
}

func (idx *Index) flagsFor(path string) *nativeFlags {
	if len(idx.compilations) == 0 {
		return idx.native
	}
	root := idx.root(filepath.Dir(path))
	return idx.compilations[root].selectFlags(path, idx.native)
}

func nativeMacroKey(profile *nativeFlags) string {
	if profile == nil {
		return ""
	}
	return profile.cacheID
}

// CompilationCommands replaces one root's build input. A nil slice denotes
// deletion. An empty or malformed overlay masks the previous disk version.
// Return only loaded sources whose syntax facts require rebuilding. Include
// edges are resolved on demand using the newly selected search paths.
func (idx *Index) CompilationCommands(root, dir string, data []byte) ([]string, bool) {
	old := idx.compilations[root]
	if data == nil && old == nil || data != nil && old != nil && old.dir == dir && old.digest == sha256.Sum256(data) {
		return nil, false
	}
	var next *compilationDatabase
	if data == nil {
		delete(idx.compilations, root)
	} else {
		next = readCompilationDatabase(root, dir, data)
		if idx.compilations == nil {
			idx.compilations = make(map[string]*compilationDatabase)
		}
		idx.compilations[root] = next
	}
	var changed []string
	for path, f := range idx.files {
		if f.lang != "c" && f.lang != "cpp" || idx.root(f.dir) != root {
			continue
		}
		if nativeMacroKey(old.selectFlags(path, idx.native)) != nativeMacroKey(next.selectFlags(path, idx.native)) {
			changed = append(changed, path)
		}
	}
	return changed, true
}

func (idx *Index) CompilationState(root string) protocol.ParseState {
	if db := idx.compilations[root]; db != nil {
		if db.blocked {
			return protocol.Failed
		}
		if db.partial {
			return protocol.Partial
		}
	}
	return protocol.Parsed
}

func (idx *Index) CompilationUsage() footprint.Usage {
	if idx == nil || len(idx.compilations) == 0 {
		return footprint.Usage{}
	}
	stats := footprint.Usage{Files: len(idx.compilations), Bytes: footprint.Entries(idx.compilations)}
	for _, db := range idx.compilations {
		stats.Bytes += db.bytes
	}
	return stats
}
