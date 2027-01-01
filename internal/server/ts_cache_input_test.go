package server

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"
)

// The scratch reader used on cache hits must recognize exactly the inputs
// accepted by the workspace reader, without depending on stat metadata.
func TestScriptCachedInputVersions(t *testing.T) {
	for _, name := range []string{"file.ts", "file.js", "tsconfig.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write := tsGraphWriter(t, root)
			first := strings.Repeat(" ", 1<<16) + "{}"
			other := strings.Repeat(" ", 1<<16) + "[]"
			uri := write(name, first)
			path := filePath(uri)
			s := tsSession(t, root, "typescript", "javascript")
			v := s.typeView()
			verify := func() {
				t.Helper()
				for _, text := range []string{first, other, ""} {
					data := v.read(path)
					want := data != nil && string(data) == text
					if v.matchesScriptInput(path, sha256.Sum256([]byte(text))) != want {
						t.Fatalf("wrong cached input for %d bytes, want match %v", len(text), want)
					}
				}
			}
			verify()
			s.remember(uri, fileKey(path, []byte(first)))
			verify()
			stat, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			write(name, other)
			if err := os.Chtimes(path, stat.ModTime(), stat.ModTime()); err != nil {
				t.Fatal(err)
			}
			verify()
			s.open[uri] = document{URI: uri, Text: other}
			verify()
			delete(s.open, uri)
			s.remember(uri, fileKey(path, []byte(other)))
			verify()
			write(name, "")
			s.remember(uri, fileKey(path, []byte{}))
			verify()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			verify()
		})
	}
}
