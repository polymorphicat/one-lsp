package protocol

import (
	"strings"
	"unicode/utf8"
)

// ContainsSymbol matches an already lowercased workspace query. Most names
// are short ASCII identifiers. Avoid allocating one string per declaration,
// while retaining the exact Unicode mapping used by strings.ToLower.
func ContainsSymbol(name, lower string) bool {
	if lower == "" {
		return true
	}
	if len(lower) > 64 {
		return strings.Contains(strings.ToLower(name), lower)
	}
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			return strings.Contains(strings.ToLower(name), lower)
		}
		if asciiLower(name[i]) != lower[0] || len(name)-i < len(lower) {
			continue
		}
		j := 1
		for j < len(lower) && asciiLower(name[i+j]) == lower[j] {
			j++
		}
		if j == len(lower) {
			return true
		}
	}
	return false
}

// SymbolFilter rules out files using trigrams of their actual declaration
// names. A positive result always needs ContainsSymbol. Short queries and
// providers without filters fall through to the ordinary search.
type SymbolFilter [32]uint64

func (filter *SymbolFilter) Add(name string) {
	// Keep the common ASCII path allocation-free. Unicode folding can
	// change both byte lengths and trigram boundaries (e.g. K -> k).
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			name = strings.ToLower(name)
			break
		}
	}
	for i := 2; i < len(name); i++ {
		k, bit := trigram(asciiLower(name[i-2]), asciiLower(name[i-1]), asciiLower(name[i]))
		filter[k] |= bit
	}
}

func (filter *SymbolFilter) MayContain(lower string) bool {
	if filter == nil {
		return true
	}
	// Long queries only need a prefix to reject a file.
	for i := 2; i < min(16, len(lower)); i++ {
		k, bit := trigram(lower[i-2], lower[i-1], lower[i])
		if filter[k]&bit == 0 {
			return false
		}
	}
	return true
}

func trigram(a, b, c byte) (uint32, uint64) {
	hash := (uint32(a)<<16 | uint32(b)<<8 | uint32(c)) * 0x9e3779b1
	return hash >> 27, 1 << ((hash >> 21) & 63)
}

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
