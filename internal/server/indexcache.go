package server

import (
	"crypto/sha256"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/protocol"
)

// Only the ordinary workspace session opens a store. Read-only snapshots must
// never read or populate the user's cache.
func (w *workspace) openCache() {
	dir := os.Getenv("ONE_LSP_INDEX_CACHE")
	if dir == "off" {
		return
	}
	if dir == "" {
		if root := os.Getenv("ONE_LSP_CACHE"); root != "" {
			dir = filepath.Join(root, ".index")
		} else {
			base, err := os.UserCacheDir()
			if err != nil {
				w.cacheFailed = true
				return
			}
			dir = filepath.Join(base, "one-lsp", "index")
		}
	}
	db, err := sqlite.Open(dir)
	if err != nil {
		log.Printf("index cache unavailable, continuing in memory: %v", err)
		w.cacheFailed = true
		return
	}
	w.cache = indexcache.New(db)
}

// Bump namespaces on parser or format changes. The basename determines the
// Kotlin facade and script dialect, and selects Go test variants. Directory
// context, constraints and dependency resolution are reapplied on every load.
func fileKey(path string, data []byte) indexcache.Key {
	return fileKeyDigest(path, sha256.Sum256(data))
}

func fileKeyDigest(path string, digest [sha256.Size]byte) indexcache.Key {
	ns := "kotlin-v7:" // source type parameters for call diagnostics
	id := sourceLanguage(path)
	if id == "groovy" || id == "gradle" {
		ns = "groovy-v2:" // static owner methods in collection predicates
	} else if id == "maven" {
		ns = "build-v1:"
	} else if protocol.GradleScript(path) {
		ns = "gradle-kts-v8:" // shadowed script receivers and task name arguments
	} else if id == "scala" {
		ns = "scala-v6:" // generic bases, tuple projections and placeholder arguments
	} else if strings.HasSuffix(path, ".java") {
		ns = "java-v10:" // Java array dimensions after declarators
	} else if strings.HasSuffix(path, ".go") {
		ns = "go-v2:" + runtime.Version() + ":"
	} else if language(path) == "lexical" {
		ns = "lexical-v1:" + id + ":"
		switch id {
		case "perl":
			ns = "perl-v3:" // discard mutated Exporter lists
		case "clojure":
			ns = "clojure-v2:" // declarations introduced by clojure.test/deftest
		case "haskell":
			ns = "haskell-v2:" // instance-local method definitions
		}
		if id == "julia" {
			ns = "julia-v2:" // module-owned includes and uses inside qualified methods
		}
		if id == "lua" {
			ns = "lua-v14:" // captured Lua receivers with a single import source
		}
		if id == "javascript" {
			ns = "javascript-v8:" // searchable class members
		}
		if id == "typescript" {
			ns = "ecma-v6:" + id + ":" // searchable type members
		}
		if id == "csharp" {
			ns = "csharp-v9:" // declaration scopes and directed implementation metadata
		}
		if id == "php" {
			ns = "php-v7:" // concrete classes, method bodies and signature completeness
		}
		if id == "shellscript" {
			ns = "shellscript-v5:" // function shadowing and unset across sourced scripts
		}
		if id == "powershell" {
			ns = "powershell-v4:" // only unmodified build inputs and module buffers
		}
		if id == "zig" {
			ns = "zig-v6:" // result locations, inline parameters and allocator arguments
		}
		if id == "dart" {
			ns = "dart-v7:" // getter reads and references held by inferred values
		}
		if id == "rust" {
			ns = "rust-v6:" // searchable impl and trait members
		}
		if id == "cpp" {
			ns = "native-v8:cpp:" // integer aliases and feature predicates
		}
		if id == "c" {
			ns = "native-v13:c:" // shared preprocessor state with C++
		}
		if id == "python" {
			ns = "python-v14:" // captured cells and redirected local writes
		}
		if id == "cmake" {
			ns = "cmake-v2:" // literal header search directories
		}
	}
	if id != "go" {
		ns = "syntax-v2:" + ns
	}
	return indexcache.For(ns+filepath.Base(path), digest)
}

// The JVM and lexical indexes share file-local parsing and persistence.
// Go's build constraints and package variants have a separate update path.
type sourceIndex interface {
	Update(string, []byte) error
	Partial(string) bool
}
type cachedSourceIndex interface {
	sourceIndex
	Restore(string, *indexcache.Cache, indexcache.Key) bool
	Save(string, *indexcache.Cache, indexcache.Key)
}

func sourceState(idx sourceIndex, uri string) protocol.ParseState {
	if idx.Partial(uri) {
		return protocol.Partial
	}
	return protocol.Parsed
}

// This is the entire write path for an overlay or immutable snapshot.
// No disk cache or shared pool is reachable through the interface.
func updateSource(idx sourceIndex, uri string, data []byte) (protocol.ParseState, error) {
	if err := idx.Update(uri, data); err != nil {
		return protocol.Failed, err
	}
	return sourceState(idx, uri), nil
}

func (w *workspace) indexSource(idx cachedSourceIndex, uri string, data []byte, open bool, key indexcache.Key) (protocol.ParseState, error) {
	if open || w.cache == nil {
		return updateSource(idx, uri, data)
	}
	if idx.Restore(uri, w.cache, key) {
		return sourceState(idx, uri), nil
	}
	state, err := updateSource(idx, uri, data)
	if err == nil {
		idx.Save(uri, w.cache, key)
	}
	return state, err
}

func (w *workspace) persist(uri string, state protocol.ParseState, key indexcache.Key) {
	if w.cache == nil || state != protocol.Parsed && state != protocol.Partial {
		return
	}
	if strings.HasSuffix(uri, ".go") {
		w.goIndex.Save(uri, state, w.cache, key)
	} else if language(filePath(uri)) == "lexical" {
		w.syntax.Save(uri, w.cache, w.syntax.NativeCacheKey(filePath(uri), key))
	} else {
		w.index.Save(uri, w.cache, key)
	}
}

// A watcher notification can race a save, a newer edit, or an unrelated
// external write. Only persist the active index if disk and editor agree.
func (w *workspace) saved(uri string) {
	d, ok := w.open[uri]
	path := filePath(uri)
	if !ok || w.cache == nil || !source(path) || !w.inScope(path) {
		return
	}
	data, err := readInput(path)
	if err != nil || string(data) != d.Text {
		return
	}
	key := fileKey(path, data)
	if w.seen[uri] == key {
		return
	}
	w.release(uri)
	w.persist(uri, d.parseState, key)
	w.remember(uri, key)
}

func (w *workspace) remember(uri string, key indexcache.Key) {
	if w.seen == nil {
		w.seen = make(map[string]indexcache.Key)
	}
	w.seen[uri] = key
}

func inputSize(path string) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return 0, os.ErrInvalid
	}
	return int(info.Size()), nil
}

func readInput(path string) ([]byte, error) {
	if _, err := inputSize(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// candidateReader lends a buffer until the next read. Hash or scan these
// bytes synchronously. Copy data before parsing or retaining it. Snapshot
// blob validation uses its own revision-bound input.
func candidateReader() func(string) ([]byte, error) {
	var buf []byte
	return func(path string) ([]byte, error) {
		size, err := inputSize(path)
		if err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		// A file growing or shrinking during the scan must go through
		// normal loading. Never exclude it based on a truncated prefix.
		if cap(buf) <= size {
			buf = make([]byte, max(size+1, 32<<10))
		}
		n, err := io.ReadFull(f, buf[:size+1])
		if n == size && (err == io.EOF || err == io.ErrUnexpectedEOF) {
			return buf[:size:size], nil
		}
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
}
