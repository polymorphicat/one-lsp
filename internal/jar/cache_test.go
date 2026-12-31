package jar

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
	"github.com/polymorphicat/one-lsp/internal/indexcache/sqlite"
	"github.com/polymorphicat/one-lsp/internal/testjar"
)

func TestCachedArchivesRebindPathsAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := indexcache.New(db)
	defer c.Close()
	a, b := filepath.Join(dir, "first.jar"), filepath.Join(dir, "second.jar")
	testjar.Write(t, a, map[string][]byte{"pkg/Foo.class": testjar.Class("pkg/Foo", "pkg/First")})
	testjar.Write(t, b, map[string][]byte{"pkg/Foo.class": testjar.Class("pkg/Foo", "pkg/Second")})
	aar := filepath.Join(dir, "first.aar")
	data, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	testjar.Write(t, aar, map[string][]byte{"classes.jar": data})
	load := func(paths ...string) *Catalog {
		cat := New()
		for _, p := range paths {
			if err := cat.AddCached(p, c); err != nil {
				t.Fatal(err)
			}
		}
		c.Flush()
		return cat
	}
	load(a, b, aar)
	moved := filepath.Join(dir, "renamed.jar")
	if err := os.Rename(a, moved); err != nil {
		t.Fatal(err)
	}
	cat := load(moved, b, aar)
	if stats := c.Stats(); stats.Archives.Hits != 3 || stats.Archives.Misses != 3 {
		t.Fatal(stats)
	}
	for _, path := range []string{b, moved, aar} {
		view := cat.View([]string{path, b})
		cls, archive, err := view.Load("pkg.Foo")
		if err != nil || archive != filepath.Base(path) || (path == b) != (cls.Bases[0] == "pkg.Second") {
			t.Fatal(cls, archive, err)
		}
	}
	testjar.Write(t, b, map[string][]byte{"pkg/Bar.class": testjar.Class("pkg/Bar", "pkg/Other")})
	changed := load(b)
	if changed.Has("pkg.Foo") || !changed.Has("pkg.Bar") || c.Stats().Archives.Misses != 4 {
		t.Fatal(c.Stats())
	}
}
