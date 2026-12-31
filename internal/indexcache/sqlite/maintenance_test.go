package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

func TestUpgradeAndReclaim(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		t.Run(map[bool]string{true: "upgrade", false: "new"}[legacy], func(t *testing.T) {
			dir := t.TempDir()
			fresh := indexcache.Key{1}
			if legacy {
				db, err := sql.Open("sqlite3", filepath.Join(dir, "index-v1.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("CREATE TABLE records(key BLOB UNIQUE NOT NULL,value BLOB NOT NULL); INSERT INTO records VALUES(?,?)", fresh[:], []byte("recent")); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			s := openTest(t, dir)
			if !legacy {
				if err := s.Put([]indexcache.Record{{Key: fresh, Value: []byte("recent")}}); err != nil {
					t.Fatal(err)
				}
			}
			if b, err := s.Get(fresh); err != nil || string(b) != "recent" {
				t.Fatalf("lost fresh entry %q %v", b, err)
			}
			// Exercise expiration of real BLOB pages and preservation of a
			// recently accessed entry written by another workspace.
			old := indexcache.Key{2}
			hot := indexcache.Key{3}
			if err := s.Put([]indexcache.Record{{Key: old, Value: bytes.Repeat([]byte{1}, 6<<20)}, {Key: hot, Value: []byte("hot")}}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE records SET last_used=? WHERE key!=?", time.Now().Add(-retention+24*time.Hour).Unix(), fresh[:]); err != nil {
				t.Fatal(err)
			}
			if b, err := s.Get(hot); err != nil || string(b) != "hot" {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				t.Fatal(err)
			}
			before := s.DiskBytes()
			if err := s.sweep(context.Background(), time.Now().Add(48*time.Hour)); err != nil {
				t.Fatal(err)
			}
			after := s.DiskBytes()
			t.Logf("database+WAL+SHM before %d, after %d", before, after)
			if after >= before-1<<20 {
				t.Fatal("did not return free pages to OS")
			}
			var mode int
			if err := s.db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil || mode != 2 {
				t.Fatal(mode, err)
			}
			if b, err := s.Get(old); b != nil || err != nil {
				t.Fatal("expired record", len(b), err)
			}
			for _, key := range []indexcache.Key{fresh, hot} {
				if b, err := s.Get(key); b == nil || err != nil {
					t.Fatal("missing current record", err)
				}
			}
		})
	}
}

func TestPeriodicExpiryWithoutWrites(t *testing.T) {
	dir := t.TempDir()
	s, err := open(dir, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	key := indexcache.Key{1}
	if err := s.Put([]indexcache.Record{{Key: key, Value: []byte("old")}}); err != nil {
		t.Fatal(err)
	}
	// Force two distinct rounds so a sweep at open alone cannot pass.
	for i := 0; i < 2; i++ {
		if _, err := s.db.Exec("INSERT OR REPLACE INTO records(key,value,last_used) VALUES(?,?,1)", key[:], []byte("old")); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM records").Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no periodic cleanup")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Fatal(err)
	}
}

func TestHitsProtectHotRecordsUnderPressure(t *testing.T) {
	s := openTest(t, t.TempDir())
	s.limit = 400 << 10
	value := bytes.Repeat([]byte{0x12}, 800)
	hot := indexcache.Key{}
	for i := 0; i < 340; i++ {
		if err := s.Put([]indexcache.Record{{Key: indexcache.Key{byte(i), byte(i >> 8)}, Value: value}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("UPDATE records SET last_used=?", time.Now().Add(-72*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(hot); b == nil || err != nil {
		t.Fatal("expected hot candidate", err)
	}
	if err := s.Put([]indexcache.Record{{Key: indexcache.Key{1, 3}, Value: bytes.Repeat([]byte{1}, 160<<10)}}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(indexcache.Key{1}); b != nil || err != nil {
		t.Fatal("cold entry survived", err)
	}
	if b, err := s.Get(hot); b == nil || err != nil {
		t.Fatal("hot entry evicted", err)
	}
}
