package protocol

import (
	"strings"
	"testing"
)

func TestSymbolMatchingUnicodeAndASCII(t *testing.T) {
	names := []string{"", "name", "alPhaKeyList", "long.Name", "KeyName", "ıİi", "日本語.List", "AΣȺ", "ab\xffc", strings.Repeat("Hello", 20)}
	for _, name := range names {
		for _, needle := range append(names, "KEy", "LIST", "aΣⱥ", "語.", "eyl", "na") {
			q := strings.ToLower(needle)
			if got := ContainsSymbol(name, q); got != strings.Contains(strings.ToLower(name), q) {
				t.Errorf("match(%q, %q) = %t", name, q, got)
			}
		}
	}
	if n := testing.AllocsPerRun(100, func() {
		if !ContainsSymbol("VeryLongTypeName", "typename") {
			t.Fatal("missing match")
		}
	}); n != 0 {
		t.Errorf("ASCII lookup allocated %v times", n)
	}
}

func FuzzContainsSymbol(f *testing.F) {
	f.Add("İstanbul", "ist")
	f.Add("GoABΓ", "bγ")
	f.Fuzz(func(t *testing.T, name, needle string) {
		q := strings.ToLower(needle)
		if ContainsSymbol(name, q) != strings.Contains(strings.ToLower(name), q) {
			t.Fatalf("mismatch for %q, %q", name, needle)
		}
	})
}
