package server

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/polymorphicat/one-lsp/internal/golang"
	"github.com/polymorphicat/one-lsp/internal/jvm"
	"github.com/polymorphicat/one-lsp/internal/lexical"
	"github.com/polymorphicat/one-lsp/internal/protocol"
	"github.com/polymorphicat/one-lsp/internal/syntax"
	ts "github.com/tree-sitter/go-tree-sitter"
)

// Independently exercise unmodified files throughout the pinned checkouts.
// The direct LSP benchmark tests targeted mutations. Here we look for drift,
// intersecting ranges and changes to the parse tree in unrelated files.
func TestFormattingProjectSample(t *testing.T) {
	root := os.Getenv("ONE_LSP_FORMAT_SAMPLES")
	if root == "" {
		t.Skip("set ONE_LSP_FORMAT_SAMPLES to the prepared edit projects")
	}
	for _, lang := range []string{"go", "java", "kotlin", "scala", "python", "typescript", "javascript", "csharp", "c", "cpp", "php", "shellscript", "rust"} {
		t.Run(lang, func(t *testing.T) {
			var paths []string
			dir := filepath.Join(root, lang)
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.Type().IsRegular() || sourceLanguage(path) != lang {
					return nil
				}
				info, err := d.Info()
				if err == nil && info.Size() >= 400 && info.Size() <= 96<<10 {
					paths = append(paths, path)
				}
				return err
			})
			if err != nil || len(paths) == 0 {
				t.Fatalf("no sources for %s (%v)", lang, err)
			}
			count := min(48, len(paths))
			changed := 0
			for i := 0; i < count; i++ {
				path := paths[i*len(paths)/count]
				t.Run(strings.TrimPrefix(path, dir+string(filepath.Separator)), func(t *testing.T) {
					if checkProjectFormat(t, path, lang) {
						changed++
					}
				})
			}
			t.Logf("sampled=%d changed=%d", count, changed)
		})
	}
}

func checkProjectFormat(t *testing.T, path, lang string) bool {
	src, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(src) {
		t.Fatalf("expected UTF-8 source: %v", err)
	}
	src = bytes.TrimPrefix(src, []byte("\uFEFF"))
	grammar := lexical.Grammar(path)
	if language(path) == "jvm" {
		grammar = jvm.Grammar(path)
	}
	opts := syntax.FormatOptions{TabSize: 4, InsertSpaces: true}
	format := func(input []byte) []protocol.TextEdit {
		if lang == "go" {
			return golang.Format(string(input))
		}
		return formatSource(path, input, grammar, opts)
	}
	edits := format(src)
	if len(edits) == 0 {
		return false
	}
	text := string(src)
	var buf bytes.Buffer
	last := 0
	for _, e := range edits {
		a, ok := protocol.Offset(text, e.Range.Start)
		b, endOK := protocol.Offset(text, e.Range.End)
		if !ok || !endOK || a < last || b < a {
			t.Fatalf("invalid edit %+v", e)
		}
		if lang != "go" && (strings.Trim(text[a:b], " \t") != "" || strings.Trim(e.NewText, " \t") != "") {
			t.Fatalf("unexpected token edit %+v", e)
		}
		buf.Write(src[last:a])
		buf.WriteString(e.NewText)
		last = b
	}
	buf.Write(src[last:])
	out := buf.Bytes()
	if more := format(out); len(more) > 0 {
		t.Errorf("second pass produced %d edits, first %+v", len(more), more[0])
	}
	if grammar != nil && lang != "go" {
		parser := ts.NewParser()
		defer parser.Close()
		if err := parser.SetLanguage(grammar); err != nil {
			t.Fatal(err)
		}
		tree := func(data []byte) string {
			parsed := parser.Parse(data, nil)
			defer parsed.Close()
			return parsed.RootNode().ToSexp()
		}
		if orig, newTree := tree(src), tree(out); orig != newTree {
			t.Errorf("formatting changed syntax structure")
		}
	}
	return true
}
