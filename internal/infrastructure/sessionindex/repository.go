// Package sessionindex stores rebuildable projections of local session history.
package sessionindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type Repository struct {
	path   string
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

var _ ports.SessionIndexStore = (*Repository)(nil)

// New defers opening the cache until an index operation actually needs it.
func New(path string) *Repository {
	return &Repository{path: path}
}

func (r *Repository) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.db == nil {
		return nil
	}
	err := r.db.Close()
	r.db = nil
	return err
}

func (r *Repository) open(ctx context.Context) (*sql.DB, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.closed {
		return nil, errors.New("session index is closed")
	}
	if r.db != nil {
		return r.db, nil
	}
	if r.path == "" {
		return nil, errors.New("session index cache directory is unavailable")
	}
	path, err := filepath.Abs(r.path)
	if err != nil {
		return nil, err
	}
	if err := privateFile(path); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=rw&_pragma=busy_timeout(1000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if err := enableWAL(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable session index WAL: %w", err)
	}
	if _, err := db.ExecContext(ctx, schema+transcriptSearchSchema+episodeSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize session index schema: %w", err)
	}
	r.db = db
	return db, nil
}

func enableWAL(ctx context.Context, db *sql.DB) error {
	// Two first-time openers can deadlock on the journal mode change. SQLite
	// skips its busy handler in that case, so retry this pragma briefly.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		var mode string
		err := db.QueryRowContext(ctx, `PRAGMA journal_mode=WAL`).Scan(&mode)
		if err == nil {
			if mode != "wal" {
				return fmt.Errorf("session index requires WAL, got %q", mode)
			}
			return nil
		}
		var busy *sqlite.Error
		if !errors.As(err, &busy) || busy.Code() != sqlite3.SQLITE_BUSY {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func privateFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	parent, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !parent.IsDir() || parent.Mode().Perm()&0o077 != 0 {
		return errors.New("session index directory must be private and not a symlink")
	}
	// Precreate privately so SQLite's WAL and shared memory inherit its mode.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return file.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("session index must be a private regular file")
	}
	return nil
}

func (r *Repository) Checkpoint(ctx context.Context, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (ports.SessionIndexCheckpoint, error) {
	db, err := r.open(ctx)
	if err != nil {
		return ports.SessionIndexCheckpoint{}, err
	}
	return readCheckpoint(ctx, db, scope, projection)
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readCheckpoint(ctx context.Context, db rowQueryer, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (ports.SessionIndexCheckpoint, error) {
	var checkpoint ports.SessionIndexCheckpoint
	err := db.QueryRowContext(ctx, `SELECT
        coalesce((SELECT cursor FROM checkpoint WHERE source=?1 AND store=?2 AND projection=?3), ''),
        coalesce((SELECT epoch FROM scope_epoch WHERE source=?1 AND store=?2), 0)`,
		scope.Source, scope.StoreID, projection).Scan(&checkpoint.Cursor, &checkpoint.Epoch)
	return checkpoint, err
}

func (r *Repository) Progress(ctx context.Context, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (ports.SessionIndexProgress, error) {
	db, err := r.open(ctx)
	if err != nil {
		return ports.SessionIndexProgress{}, err
	}
	var progress ports.SessionIndexProgress
	var updated int64
	err = db.QueryRowContext(ctx, `SELECT complete, updated FROM checkpoint WHERE source=? AND store=? AND projection=?`,
		scope.Source, scope.StoreID, projection).Scan(&progress.Complete, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.SessionIndexProgress{}, nil
	}
	if err == nil {
		progress.UpdatedAt = time.Unix(0, updated)
	}
	return progress, err
}

const schema = `
CREATE TABLE IF NOT EXISTS checkpoint (
    source TEXT NOT NULL, store TEXT NOT NULL, projection TEXT NOT NULL,
    cursor TEXT NOT NULL, complete INTEGER NOT NULL, updated INTEGER NOT NULL,
    PRIMARY KEY (source, store, projection)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS scope_epoch (
    source TEXT NOT NULL, store TEXT NOT NULL, epoch INTEGER NOT NULL,
    PRIMARY KEY (source, store)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS forgotten (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL,
    PRIMARY KEY (source, store, id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS catalog (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL, revision TEXT NOT NULL,
    locator TEXT NOT NULL, activity_sec INTEGER NOT NULL, activity_nsec INTEGER NOT NULL,
    parent_source TEXT NOT NULL, parent_id TEXT NOT NULL, metadata BLOB NOT NULL,
    PRIMARY KEY (source, store, id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS catalog_activity ON catalog (source, store, activity_sec DESC, activity_nsec DESC, id);
CREATE INDEX IF NOT EXISTS catalog_parent ON catalog (source, store, parent_source, parent_id);
CREATE INDEX IF NOT EXISTS catalog_project_activity ON catalog
    (source, store, json_extract(CAST(metadata AS TEXT), '$.CWD'), activity_sec DESC, activity_nsec DESC, id);

CREATE TABLE IF NOT EXISTS transcript (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL, revision TEXT NOT NULL,
    entries BLOB NOT NULL,
    PRIMARY KEY (source, store, id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS token_usage (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL, revision TEXT NOT NULL,
    PRIMARY KEY (source, store, id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS token_event (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL,
    at_sec INTEGER NOT NULL, at_nsec INTEGER NOT NULL,
    model TEXT NOT NULL, project TEXT NOT NULL,
    total INTEGER NOT NULL, cacheable INTEGER NOT NULL, cached INTEGER NOT NULL,
    FOREIGN KEY (source, store, id) REFERENCES token_usage (source, store, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS token_event_session ON token_event (source, store, id);
CREATE INDEX IF NOT EXISTS token_event_time ON token_event (source, store, at_sec, at_nsec);
`
