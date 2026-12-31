package sqlite

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func openTest(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestSharedWAL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "索引 #1 ?")
	a, b := openTest(t, dir), openTest(t, dir)
	var journal string
	if err := a.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
		t.Fatal(journal, err)
	}
	if info, err := os.Stat(a.path); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal(info, err)
	}
	var wg sync.WaitGroup
	for id, db := range []*Store{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 30 {
				r := indexcache.Record{Key: indexcache.Key{byte(id), byte(i)}, Value: []byte(fmt.Sprint(id, i))}
				if err := db.Put([]indexcache.Record{r}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	for id, reader := range []*Store{b, a} {
		for i := range 30 {
			v, err := reader.Get(indexcache.Key{byte(id), byte(i)})
			if err != nil || string(v) != fmt.Sprint(id, i) {
				t.Fatal(id, i, string(v), err)
			}
		}
	}
	if a.DiskBytes() == 0 {
		t.Fatal("missing DB size")
	}
}

func TestBudgetAndRollback(t *testing.T) {
	db := openTest(t, t.TempDir())
	db.limit = 384 << 10
	value := bytes.Repeat([]byte{1}, 2048)
	for n := range 4 {
		var batch []indexcache.Record
		for i := range 50 {
			batch = append(batch, indexcache.Record{Key: indexcache.Key{byte(n), byte(i)}, Value: value})
		}
		if err := db.Put(batch); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := db.Get(indexcache.Key{}); err != nil || b != nil {
		t.Fatal("oldest entry not pruned", err)
	}
	key := indexcache.Key{3, 49}
	if b, err := db.Get(key); err != nil || !bytes.Equal(b, value) {
		t.Fatal("latest entry missing", err)
	}
	if err := db.Put([]indexcache.Record{{Key: key, Value: []byte("changed")}, {}}); err == nil {
		t.Fatal("expected failed batch")
	}
	if b, err := db.Get(key); err != nil || !bytes.Equal(b, value) {
		t.Fatal("partial batch became visible", err)
	}
}
