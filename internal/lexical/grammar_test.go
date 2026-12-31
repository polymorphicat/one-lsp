package lexical

import (
	"testing"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func TestAdditionalGrammars(t *testing.T) {
	for _, tc := range []struct{ lang, valid, broken string }{
		{"dart", "int inc(int x) => x + 1;", "int inc(int x) => ;"},
		{"lua", "local function inc(x) return x + 1 end", "local function inc(x) return x + 1"},
		{"zig", "pub fn inc(x: i32) i32 { return x + 1; }", "pub fn inc(x: i32) i32 { return x + ; }"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			path := "inc." + tc.lang
			if Language(path) != tc.lang || Family(path) != tc.lang {
				t.Fatalf("invalid source classification for %s", path)
			}
			parser := ts.NewParser()
			defer parser.Close()
			if err := parser.SetLanguage(Grammar(path)); err != nil {
				t.Fatal(err)
			}
			for _, input := range []string{tc.valid, tc.broken} {
				tree := parser.Parse([]byte(input), nil)
				defer tree.Close()
				if root := tree.RootNode(); root.HasError() != (input == tc.broken) {
					t.Errorf("unexpected parse for %q: %s", input, root.ToSexp())
				}
			}
		})
	}
}
