package protocol

import (
	"strings"
	"testing"
)

func TestSymbolMatchingUnicodeAndASCII(t *testing.T) {
	names := []string{"", "name", "alPhaKeyList", "long.Name", "KeyName", "ıİi", "日本語.List", "AΣȺ", "ab\xffc", strings.Repeat("Hello", 20)}
	var absent SymbolFilter
	if absent.MayContain("missing") || !absent.MayContain("ab") || !(*SymbolFilter)(nil).MayContain("missing") {
		t.Error("empty filters must only rule out trigrams")
	}
	for _, name := range names {
		var filter SymbolFilter
		filter.Add(name)
		for _, needle := range append(names, "KEy", "LIST", "aΣⱥ", "語.", "eyl", "na") {
			q := strings.ToLower(needle)
			if strings.Contains(strings.ToLower(name), q) && !filter.MayContain(q) {
				t.Errorf("filter excluded %q for %q", name, q)
			}
			if got := ContainsSymbol(name, q); got != strings.Contains(strings.ToLower(name), q) {
				t.Errorf("match(%q, %q) = %t", name, q, got)
			}
		}
	}
	if n := testing.AllocsPerRun(100, func() {
		var filter SymbolFilter
		filter.Add("VeryLongTypeName")
		if !filter.MayContain("typename") || !ContainsSymbol("VeryLongTypeName", "typename") {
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
		var filter SymbolFilter
		filter.Add(name)
		if (filter.MayContain(q) && ContainsSymbol(name, q)) != strings.Contains(strings.ToLower(name), q) {
			t.Fatalf("mismatch for %q, %q", name, needle)
		}
	})
}
