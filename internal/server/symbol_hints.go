package server

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// A pending file gets a small filter of folded four-byte substrings. A
// missing bit can rule it out. A match is never a declaration: the normal
// version-aware reader and parser still have to confirm the actual symbol.
// Limit retained filters to four MiB plus the keys shared with the manifest.
const maxSymbolHints = 16 << 10

type symbolHint [32]uint64

type symbolScan struct{ scope, word string }

func (m *manifest) dropSymbolHint(path string) {
	if m.tsReferences != nil && (sourceLanguage(path) == "typescript" || sourceLanguage(path) == "javascript") {
		m.tsReferences = nil
	}
	delete(m.tsWords, path)
	if len(m.tsWords) == 0 {
		m.tsWords = nil
	}
	m.dropPendingSymbolHint(path)
}

func (m *manifest) dropPendingSymbolHint(path string) {
	delete(m.symbolHints, path)
	if len(m.symbolHints) == 0 {
		m.symbolHints = nil
	}
}

func symbolBit(src []byte) (uint32, uint64) {
	hash := binary.LittleEndian.Uint32(src) * 0x9e3779b1
	return hash >> 27, 1 << ((hash >> 21) & 63)
}

func (h *symbolHint) add(folded []byte) {
	for i := 0; i+4 <= len(folded); i++ {
		slot, mask := symbolBit(folded[i:])
		h[slot] |= mask
	}
}

func (h *symbolHint) mayContain(word []byte) bool {
	if h != nil {
		for i := 0; i+4 <= len(word); i++ {
			slot, mask := symbolBit(word[i:])
			if h[slot]&mask == 0 {
				return false
			}
		}
	}
	return true
}

// Search bare identifiers only in providers whose outline names occur
// literally in the file. Spring labels, generated names and qualified
// paths may not have contiguous source bytes.
func (q *loadQuery) workspaceSymbols(query string) {
	if q.loaded == len(q.files) {
		return
	}
	key := symbolScan{word: strings.ToLower(query)}
	// Only the set of pending files is cached. Unsaved buffers always
	// participate through the live indexes, even for a repeated query.
	if q.symbolScans[key] {
		return
	}
	word := []byte(key.word)
	if len(word) == 0 || len(word) > 128 || q.peek == nil || len(q.files)-q.loaded < 32 || !plainSymbol(word) {
		q.all()
		return
	}
	var eager []string
	var scratch []byte
	candidates := q.scanCandidates(func(path string) bool {
		switch sourceLanguage(path) {
		case "dart":
			// The constructor key Class.new[.suffix] contains an implicit
			// "new" even if its source only spells Class() or Class.suffix().
			if strings.Contains("new", key.word) {
				eager = append(eager, path)
				return false
			}
			fallthrough
		case "go", "typescript", "javascript", "python", "zig", "lua", "rust":
			return q.symbolHints[path].mayContain(word)
		default:
			eager = append(eager, path)
			return false
		}
	}, func(path string, data []byte) bool {
		if lang := sourceLanguage(path); (lang == "typescript" || lang == "javascript") && bytes.Contains(data, []byte("\\u")) {
			return true
		}
		scratch = foldedSource(scratch[:0], data)
		folded := scratch
		if bytes.Contains(folded, word) {
			return true
		}
		if q.needSymbolHint(path) {
			q.saveSymbolHint(path, folded)
		}
		return false
	})
	q.loadFiles(append(candidates, eager...))
	q.rememberSymbolScan(key)
}

func (q *loadQuery) needSymbolHint(path string) bool {
	return q.symbolHints[path] == nil && len(q.symbolHints)+len(q.tsWords) < maxSymbolHints
}

func (q *loadQuery) saveSymbolHint(path string, folded []byte) {
	h := new(symbolHint)
	h.add(folded)
	if q.symbolHints == nil {
		q.symbolHints = make(map[string]*symbolHint)
	}
	q.symbolHints[path] = h
}

func (q *loadQuery) rememberSymbolScan(key symbolScan) {
	if q.cancelled() || q.failed != 0 || q.loaded == len(q.files) || len(key.word) > 128 {
		return
	}
	if q.symbolScans == nil || len(q.symbolScans) >= 64 {
		q.symbolScans = make(map[symbolScan]bool)
	}
	q.symbolScans[key] = true
}

// Candidate reads borrow the session's input buffer. Use a separate scratch
// buffer for the common ASCII case and match strings.ToLower for Unicode.
func foldedSource(dst, data []byte) []byte {
	if cap(dst) < len(data) {
		dst = make([]byte, 0, max(len(data), 32<<10))
	}
	for _, c := range data {
		if c >= 128 {
			return bytes.ToLower(data)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst
}

func plainSymbol(query []byte) bool {
	for _, b := range query {
		if !(b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '$') {
			return false
		}
	}
	return true
}

// A negative scan only rules out pending sources in the same scope.
// Recheck aliases, imports and receivers against the live index, including
// unsaved documents. The match function must admit every possible use.
func (q *loadQuery) callerCandidates(key symbolScan, related func(string) bool, match func([]byte, []byte) bool) {
	if q.symbolScans[key] {
		return
	}
	needle := []byte(key.word)
	folded := bytes.ToLower(needle)
	var scratch []byte
	mayMatch := func(p string) bool {
		return related(p) && q.symbolHints[p].mayContain(folded)
	}
	q.loadFiles(q.scanCandidates(mayMatch, func(path string, data []byte) bool {
		if match(data, needle) {
			return true
		}
		if q.needSymbolHint(path) {
			scratch = foldedSource(scratch[:0], data)
			q.saveSymbolHint(path, scratch)
		}
		return false
	}))
	q.rememberSymbolScan(key)
}

func containsIdentifier(src, word []byte) bool {
	return containsSpelling(src, word, bytes.Index)
}

// Match bytes or an open editor string without copying the source. Keep
// Unicode, dollar signs and template expressions for the language parser.
// Adjacent ASCII letters, digits or underscores can exclude a separate name.
func containsSpelling[S string | []byte](src, word S, index func(S, S) int) bool {
	return boundedSpelling(src, word, index, identifierByte)
}

func boundedSpelling[S string | []byte](src, word S, index func(S, S) int, part func(byte) bool) bool {
	if len(word) == 0 {
		return true
	}
	for start := 0; start < len(src); {
		i := index(src[start:], word)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(word)
		if (i == 0 || !part(src[i-1])) && (end == len(src) || !part(src[end])) {
			return true
		}
		start = end
	}
	return false
}

func identifierByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
