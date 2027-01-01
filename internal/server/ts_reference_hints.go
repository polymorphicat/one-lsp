package server

import "hash/maphash"

// Four-byte substring filters saturate quickly on large modules. The member
// search needs whole names only. Keep two bits per ASCII identifier in the
// same bounded hint budget and invalidate on the same file changes. Unicode
// queries bypass the filter. A hit always requires a fresh versioned read.
type tsWordHint symbolHint

var tsWordSeed = maphash.MakeSeed()

func tsWordBit(hash uint64) (uint64, uint64) {
	return (hash >> 6) & uint64(len(tsWordHint{})-1), 1 << (hash & 63)
}

func (h *tsWordHint) mayContain(hash uint64) bool {
	if h == nil {
		return true
	}
	a, bit := tsWordBit(hash)
	b, next := tsWordBit(hash >> 32)
	return h[a]&bit != 0 && h[b]&next != 0
}

func (m *manifest) rememberTSWords(path string, data []byte) {
	if data == nil || m.tsWords[path] != nil || len(m.tsWords)+len(m.symbolHints) >= maxSymbolHints {
		return
	}
	var h tsWordHint
	for start := 0; start < len(data); start++ {
		end := start
		for end < len(data) && (identifierByte(data[end]) || data[end] == '$') {
			end++
		}
		if start < end {
			hash := maphash.Bytes(tsWordSeed, data[start:end])
			a, bit := tsWordBit(hash)
			b, next := tsWordBit(hash >> 32)
			h[a] |= bit
			h[b] |= next
			start = end
		}
	}
	if m.tsWords == nil {
		m.tsWords = make(map[string]*tsWordHint)
	}
	m.tsWords[path] = &h
}
