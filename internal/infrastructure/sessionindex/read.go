package sessionindex

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
)

func (r *Repository) ListCatalog(ctx context.Context, scopes []entity.SessionIndexScope, limit int) ([]entity.IndexedSession, error) {
	scopes = uniqueScopes(scopes)
	if len(scopes) == 0 {
		return nil, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = -1
	}
	// The global top N can only use each store's top N. Read those by index
	// instead of sorting every row across configured stores.
	var parts []string
	var args []any
	for _, scope := range scopes {
		parts = append(parts, `SELECT * FROM (
            SELECT source, store, id, revision, locator, activity_sec, activity_nsec, metadata
            FROM catalog WHERE source=? AND store=?
            ORDER BY activity_sec DESC, activity_nsec DESC, id LIMIT ?
        )`)
		args = append(args, scope.Source, scope.StoreID, limit)
	}
	query := `SELECT revision, locator, metadata FROM (` + strings.Join(parts, " UNION ALL ") + `)
        ORDER BY activity_sec DESC, activity_nsec DESC, source, id, store LIMIT ?`
	rows, err := db.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.IndexedSession
	for rows.Next() {
		row, err := scanCatalog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Repository) ReadCatalogSession(ctx context.Context, scope entity.SessionIndexScope, ref entity.SessionRef) (*entity.IndexedSession, error) {
	if ref.Source != scope.Source {
		return nil, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	row, err := scanCatalog(db.QueryRowContext(ctx, `SELECT revision, locator, metadata FROM catalog
        WHERE source=? AND store=? AND id=?`, scope.Source, scope.StoreID, ref.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func scanCatalog(scanner interface{ Scan(...any) error }) (entity.IndexedSession, error) {
	var row entity.IndexedSession
	var data []byte
	if err := scanner.Scan(&row.Revision, &row.Locator, &data); err != nil {
		return row, err
	}
	return row, json.Unmarshal(data, &row.Metadata)
}

func (r *Repository) ReadInspection(ctx context.Context, scope entity.SessionIndexScope, ref entity.SessionRef) (*entity.SessionInspection, error) {
	if ref.Source != scope.Source {
		return nil, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	var row entity.SessionInspection
	var metadata, entries []byte
	err = db.QueryRowContext(ctx, `SELECT c.metadata, t.revision, t.entries
        FROM catalog c JOIN transcript t USING (source, store, id)
        WHERE c.source=? AND c.store=? AND c.id=?`, scope.Source, scope.StoreID, ref.ID).
		Scan(&metadata, &row.Revision, &entries)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(metadata, &row.Metadata); err != nil {
		return nil, err
	}
	var reader entryReader
	err = reader.visit(ctx, entries, func(entry entity.SessionEntry) bool {
		row.Entries = append(row.Entries, entry)
		return false
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *Repository) MatchIndexedTranscripts(ctx context.Context, scope entity.SessionIndexScope, ids []string, match func(entity.SessionEntry) bool) (hits, covered []string, err error) {
	if len(ids) == 0 {
		return nil, nil, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return nil, nil, err
	}
	stmt, err := db.PrepareContext(ctx, `SELECT entries FROM transcript WHERE source=? AND store=? AND id=?`)
	if err != nil {
		return nil, nil, err
	}
	defer stmt.Close()
	var reader entryReader
	for _, id := range ids {
		var entries []byte
		err := stmt.QueryRowContext(ctx, scope.Source, scope.StoreID, id).Scan(&entries)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return hits, covered, err
		}
		found, err := reader.match(ctx, entries, match)
		if err != nil {
			return hits, covered, err
		}
		covered = append(covered, id)
		if found {
			hits = append(hits, id)
		}
	}
	return hits, covered, nil
}

type entryReader struct {
	source bytes.Reader
	gzip   gzip.Reader
}

func (r *entryReader) match(ctx context.Context, entries []byte, match func(entity.SessionEntry) bool) (bool, error) {
	found := false
	err := r.visit(ctx, entries, func(entry entity.SessionEntry) bool {
		found = match(entry)
		return found
	})
	return found, err
}

func (r *entryReader) visit(ctx context.Context, entries []byte, visit func(entity.SessionEntry) bool) error {
	r.source.Reset(entries)
	if err := r.gzip.Reset(&r.source); err != nil {
		return err
	}
	defer r.gzip.Close()
	decoder := json.NewDecoder(&r.gzip)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var entry entity.SessionEntry
		if err := decoder.Decode(&entry); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if visit(entry) {
			return nil
		}
	}
}

func (r *Repository) ReadIndexedUsage(ctx context.Context, scopes []entity.SessionIndexScope, since, until time.Time) (entity.TokenUsageTotals, error) {
	totals := make(entity.TokenUsageTotals)
	scopes = uniqueScopes(scopes)
	if len(scopes) == 0 || (!since.IsZero() && since.After(until)) {
		return totals, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return totals, err
	}
	var placeholders []string
	var args []any
	for _, scope := range scopes {
		placeholders = append(placeholders, "(?, ?)")
		args = append(args, scope.Source, scope.StoreID)
	}
	query := `WITH scopes(source, store) AS (VALUES ` + strings.Join(placeholders, ", ") + `)
        SELECT source, model, project, sum(total), sum(cacheable), sum(cached)
        FROM scopes JOIN token_event USING (source, store) WHERE (at_sec, at_nsec) <= (?, ?)`
	args = append(args, until.Unix(), until.Nanosecond())
	if !since.IsZero() {
		query += ` AND (at_sec, at_nsec) >= (?, ?)`
		args = append(args, since.Unix(), since.Nanosecond())
	}
	query += ` GROUP BY source, model, project`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return totals, err
	}
	defer rows.Close()
	for rows.Next() {
		var key entity.TokenUsageKey
		var usage entity.TokenUsage
		if err := rows.Scan(&key.Agent, &key.Model, &key.Project, &usage.Total, &usage.CacheableInput, &usage.CachedInput); err != nil {
			return totals, err
		}
		totals[key] = usage
	}
	return totals, rows.Err()
}

func uniqueScopes(scopes []entity.SessionIndexScope) []entity.SessionIndexScope {
	seen := make(map[entity.SessionIndexScope]bool, len(scopes))
	out := make([]entity.SessionIndexScope, 0, len(scopes))
	for _, scope := range scopes {
		if !seen[scope] {
			out = append(out, scope)
			seen[scope] = true
		}
	}
	return out
}
