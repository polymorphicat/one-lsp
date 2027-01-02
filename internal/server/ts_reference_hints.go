package server

import (
	"crypto/sha256"
	"hash/maphash"
)

// Four-byte substring filters saturate quickly on large modules. The member
// search needs whole names only. Keep two bits per ASCII identifier in the
// same bounded hint budget and invalidate on the same file changes. Unicode
// queries bypass the filter. A hit always requires a fresh versioned read.
type tsWordHint struct {
	// Keep the digest inside the existing 256-byte budget. A subsequent
	// first parse may reuse the hint only for these exact bytes.
	digest [sha256.Size]byte
	bits   [len(symbolHint{}) - sha256.Size/8]uint64
}

var tsWordSeed = maphash.MakeSeed()

func scriptIdentifierByte(b byte) bool { return identifierByte(b) || b == '$' }

// A false positive in the file filter must never change the set of roots
// put into compiler batches. In particular, "$dispose" is a different
// script identifier from "dispose". Use the same boundaries for both.
func containsScriptName[S string | []byte](src, word S, index func(S, S) int) bool {
	return boundedSpelling(src, word, index, scriptIdentifierByte)
}

func tsWordBit(hash uint64) (uint64, uint64) {
	return uint64(uint32(hash)>>6) % uint64(len(tsWordHint{}.bits)), 1 << (hash & 63)
}

func (h *tsWordHint) mayContain(hash uint64) bool {
	if h == nil {
		return true
	}
	a, bit := tsWordBit(hash)
	b, next := tsWordBit(hash >> 32)
	return h.bits[a]&bit != 0 && h.bits[b]&next != 0
}

func (h *tsWordHint) matches(data []byte) bool {
	return h != nil && data != nil && sha256.Sum256(data) == h.digest
}

func newTSWordHint(data []byte) *tsWordHint {
	h := tsWordHint{digest: sha256.Sum256(data)}
	for start := 0; start < len(data); start++ {
		end := start
		for end < len(data) && scriptIdentifierByte(data[end]) {
			end++
		}
		if start < end {
			hash := maphash.Bytes(tsWordSeed, data[start:end])
			a, bit := tsWordBit(hash)
			b, next := tsWordBit(hash >> 32)
			h.bits[a] |= bit
			h.bits[b] |= next
			start = end
		}
	}
	return &h
}

func (m *manifest) wantsTSWords(path string) bool {
	return m.tsWords[path] == nil && len(m.tsWords)+len(m.symbolHints) < maxSymbolHints
}

func (m *manifest) rememberTSWords(path string, data []byte) {
	if data != nil && m.wantsTSWords(path) {
		m.storeTSWords(path, newTSWordHint(data))
	}
}

func (m *manifest) storeTSWords(path string, hint *tsWordHint) {
	if hint == nil || !m.wantsTSWords(path) {
		return
	}
	if m.tsWords == nil {
		m.tsWords = make(map[string]*tsWordHint)
	}
	m.tsWords[path] = hint
}
