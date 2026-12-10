package opencode

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type sqliteSchema uint8

const (
	sqliteV1     sqliteSchema = 1
	sqliteV2     sqliteSchema = 2
	sqliteLegacy sqliteSchema = 3
)

func (r *SessionRepository) openHistory(ctx context.Context) (*sql.DB, sqliteSchema, error) {
	db, schema, err := r.openStorage(ctx)
	if err != nil || db != nil || r.legacyRoot == "" {
		return db, schema, err
	}
	root, err := (legacyHistory{path: r.legacyRoot}).open(ctx)
	if err != nil || root == nil {
		return nil, 0, err
	}
	defer root.Close()
	info, err := root.Lstat("session")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.IsDir() {
		return nil, 0, errors.New("OpenCode legacy session path is not a directory")
	}
	return nil, sqliteLegacy, nil
}

func (r *SessionRepository) openStorage(ctx context.Context) (*sql.DB, sqliteSchema, error) {
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if r.path == "" || r.path == ":memory:" {
		return nil, 0, nil
	}
	path, err := filepath.Abs(r.path)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("OpenCode database is not a regular file")
	}
	// A live database may have WAL data; immutable=1 would miss those commits.
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, 0, err
	}
	var schema sqliteSchema
	err = db.QueryRowContext(ctx, `
		SELECT CASE
			WHEN count(*) FILTER (WHERE name IN ('session_v2','session_message'))=2 THEN 2
			WHEN count(*) FILTER (WHERE name IN ('session','message','part'))=3 THEN 1
			ELSE 0
		END FROM sqlite_schema WHERE type='table'
	`).Scan(&schema)
	if err == nil && schema != 0 {
		return db, schema, nil
	}
	db.Close()
	if err == nil {
		err = errors.New("unsupported OpenCode SQLite schema")
	}
	return nil, 0, err
}
