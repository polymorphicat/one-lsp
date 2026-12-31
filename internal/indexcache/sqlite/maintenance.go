package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

const (
	retention     = 30 * 24 * time.Hour
	touchInterval = 24 * time.Hour
	sweepInterval = time.Hour
)

// The original cache has no timestamp. Give existing records a full retention
// period on upgrade. An ALTER with a constant default avoids rewriting blobs.
// The immediate transaction also serializes first use by simultaneous windows.
func prepare(db *sql.DB, now time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS records (
		key BLOB UNIQUE NOT NULL, value BLOB NOT NULL, last_used INTEGER NOT NULL DEFAULT (unixepoch()))`); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('records') WHERE name='last_used')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err = tx.Exec(fmt.Sprintf("ALTER TABLE records ADD COLUMN last_used INTEGER NOT NULL DEFAULT %d", now.Unix())); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS by_usage ON records(last_used)"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) maintain(ctx context.Context, interval time.Duration) {
	defer close(s.done)
	timer := time.NewTicker(interval)
	defer timer.Stop()
	for {
		if err := s.sweep(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("index cache maintenance deferred: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (s *Store) sweep(ctx context.Context, now time.Time) error {
	// Skip the write lock on the overwhelmingly common no-expiry path.
	cutoff := now.Add(-retention).Unix()
	var expired bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM records WHERE last_used < ?)", cutoff).Scan(&expired); err != nil {
		return err
	}
	if expired {
		// Bound write transactions and yield the connection between batches.
		// Concurrent processes recheck eligibility inside each DELETE.
		for i := 0; i < 64; i++ {
			res, err := s.db.ExecContext(ctx, `DELETE FROM records WHERE rowid IN (
				SELECT rowid FROM records WHERE last_used < ? ORDER BY last_used,rowid LIMIT 128)`, cutoff)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n < 128 {
				break
			}
		}
	}
	return s.reclaim(ctx)
}

func (s *Store) reclaim(ctx context.Context) error {
	var free, pages, mode int
	if err := s.db.QueryRowContext(ctx, `SELECT freelist_count,page_count,auto_vacuum
		FROM pragma_freelist_count,pragma_page_count,pragma_auto_vacuum`).Scan(&free, &pages, &mode); err != nil {
		return err
	}
	// Keep a small reserve for upcoming saves. New databases can return free
	// space incrementally. A pre-upgrade database needs a one-off VACUUM to
	// enable this mode, only worth doing after substantial deletion.
	if free < 64 {
		return nil
	}
	if mode == 0 {
		if free < 1024 || free*4 < pages {
			return nil
		}
		if _, err := s.db.ExecContext(ctx, "VACUUM"); err != nil {
			return err
		}
	} else {
		// SQLite returns a row per freed page. Exec alone would step only once.
		rows, err := s.db.QueryContext(ctx, "PRAGMA incremental_vacuum(1024)")
		if err != nil {
			return err
		}
		for rows.Next() {
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	// A busy reader can keep WAL pages pinned. Never wait indefinitely for it.
	_, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}
