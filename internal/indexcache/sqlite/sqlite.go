// Package sqlite provides the local persistent indexcache.Store.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/polymorphicat/one-lsp/internal/indexcache"
)

const budget = 256 << 20

type Store struct {
	db     *sql.DB
	get    *sql.Stmt
	path   string
	limit  int64
	cancel context.CancelFunc
	done   chan struct{}
}

func Open(dir string) (*Store, error) { return open(dir, sweepInterval) }

func open(dir string, interval time.Duration) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "index-v1.sqlite3")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("index database is not a regular file")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else {
		// Set private permissions before SQLite creates its WAL and shared memory.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil && !os.IsExist(err) {
			return nil, err
		}
		if f != nil {
			if err := f.Close(); err != nil {
				return nil, err
			}
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_busy_timeout=100&_auto_vacuum=incremental&_journal_mode=WAL&_synchronous=NORMAL&_cache_size=-1024&_txlock=immediate"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = prepare(db, time.Now()); err != nil {
		db.Close()
		return nil, err
	}
	get, err := db.Prepare("SELECT value,last_used FROM records WHERE key=? AND length(value)<=?")
	if err != nil {
		db.Close()
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	s := &Store{db: db, path: path, get: get, limit: budget, cancel: stop, done: make(chan struct{})}
	go s.maintain(ctx, interval)
	return s, nil
}

func (s *Store) Get(key indexcache.Key) ([]byte, error) {
	var v []byte
	var last int64
	err := s.get.QueryRow(key[:], indexcache.MaxRecord).Scan(&v, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	// A cache hit must still work when another writer holds the lock.
	if now := time.Now(); err == nil && last < now.Add(-touchInterval).Unix() {
		_, _ = s.db.Exec("UPDATE records SET last_used=? WHERE key=? AND last_used=?", now.Unix(), key[:], last)
	}
	return v, err
}

// Evict least recently used records, breaking ties by insertion order.
func (s *Store) Put(batch []indexcache.Record) error {
	if len(batch) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	put, err := tx.Prepare("INSERT OR REPLACE INTO records(key,value,last_used) VALUES(?,?,unixepoch())")
	if err != nil {
		return err
	}
	defer put.Close()
	for _, r := range batch {
		if _, err = put.Exec(r.Key[:], r.Value); err != nil {
			return err
		}
	}
	for {
		var live int64
		if err = tx.QueryRow("SELECT (page_count-freelist_count)*page_size FROM pragma_page_count, pragma_freelist_count, pragma_page_size").Scan(&live); err != nil {
			return err
		}
		if live <= s.limit {
			break
		}
		// INSERT OR REPLACE allocates fresh consecutive row IDs. Protect
		// the entire incoming batch, even for a cache with few large rows.
		res, err := tx.Exec(`DELETE FROM records WHERE rowid IN (
			SELECT rowid FROM records WHERE rowid <= (SELECT max(rowid) FROM records) - ?
			ORDER BY last_used,rowid LIMIT 128)`, len(batch))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			break
		}
	}
	return tx.Commit()
}

func (s *Store) DiskBytes() int64 {
	var n int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(s.path + suffix); err == nil {
			n += fi.Size()
		}
	}
	return n
}

func (s *Store) Close() error {
	s.cancel()
	<-s.done
	return errors.Join(s.get.Close(), s.db.Close())
}
