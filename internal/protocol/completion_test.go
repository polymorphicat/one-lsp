package protocol

import "testing"

func TestCompletionPrefix(t *testing.T) {
	const text = "first\r\n🚲.变量_2 rest"
	for _, tc := range []struct {
		column uint32
		prefix string
		ok     bool
	}{
		{1, "", false}, // inside a surrogate pair
		{3, "", true},
		{5, "变量", true},
		{7, "变量_2", true},
		{10, "re", true},
		{22, "", false},
	} {
		got, end, ok := CompletionPrefix(text, Position{Line: 1, Character: tc.column})
		if ok != tc.ok || got != tc.prefix || ok && text[end-len(got):end] != got {
			t.Errorf("column %d: %q offset %d ok=%v", tc.column, got, end, ok)
		}
	}
}
