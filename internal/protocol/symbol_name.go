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

func asciiLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
