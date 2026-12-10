package sessionindex

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func (r *Repository) ApplyCatalogBatch(ctx context.Context, scope entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedSession]) error {
	return applyBatch(ctx, r, scope, entity.SessionIndexCatalog, expected, batch,
		func(row entity.IndexedSession) (entity.SessionRef, string) { return row.Metadata.Ref, row.Revision },
		func(tx *sql.Tx, row entity.IndexedSession) error {
			meta := row.Metadata
			data, err := json.Marshal(meta)
			if err != nil {
				return err
			}
			activity := meta.ModifiedAt
			if activity.IsZero() {
				activity = meta.StartedAt
			}
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO catalog
                (source, store, id, revision, locator, activity_sec, activity_nsec, parent_source, parent_id, metadata)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, scope.Source, scope.StoreID, meta.Ref.ID, row.Revision,
				row.Locator, activity.Unix(), activity.Nanosecond(), meta.ParentRef.Source, meta.ParentRef.ID, data)
			return err
		})
}

func (r *Repository) ApplyTranscriptBatch(ctx context.Context, scope entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTranscript]) error {
	var compressed bytes.Buffer
	writer, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return applyBatch(ctx, r, scope, entity.SessionIndexTranscript, expected, batch,
		func(row entity.IndexedTranscript) (entity.SessionRef, string) { return row.Ref, row.Revision },
		func(tx *sql.Tx, row entity.IndexedTranscript) error {
			compressed.Reset()
			writer.Reset(&compressed)
			encoder := json.NewEncoder(writer)
			var searchText strings.Builder
			complete := true
			for _, entry := range row.Entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := encoder.Encode(entry); err != nil {
					return err
				}
				if complete && !appendSearchText(&searchText, entry) {
					complete = false
					searchText.Reset()
				}
			}
			if err := writer.Close(); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO transcript
                (source, store, id, revision, entries) VALUES (?, ?, ?, ?, ?)`,
				scope.Source, scope.StoreID, row.Ref.ID, row.Revision, compressed.Bytes())
			if err != nil || !complete {
				return err
			}
			return writeTranscriptSearch(ctx, tx, scope, row.Ref.ID, row.Revision, searchText.String())
		})
}

func (r *Repository) ApplyTokenUsageBatch(ctx context.Context, scope entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTokenUsage]) error {
	return applyBatch(ctx, r, scope, entity.SessionIndexTokenUsage, expected, batch,
		func(row entity.IndexedTokenUsage) (entity.SessionRef, string) { return row.Ref, row.Revision },
		func(tx *sql.Tx, row entity.IndexedTokenUsage) error {
			// REPLACE deletes the old revision and cascades to its events.
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO token_usage
                (source, store, id, revision) VALUES (?, ?, ?, ?)`, scope.Source, scope.StoreID, row.Ref.ID, row.Revision); err != nil {
				return err
			}
			if len(row.Events) == 0 {
				return nil
			}
			stmt, err := tx.PrepareContext(ctx, `INSERT INTO token_event
                (source, store, id, at_sec, at_nsec, model, project, total, cacheable, cached)
                VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, event := range row.Events {
				project := event.Project
				if project != "" {
					project = filepath.Clean(project)
				}
				if _, err := stmt.ExecContext(ctx, scope.Source, scope.StoreID, row.Ref.ID, event.At.Unix(),
					event.At.Nanosecond(), event.Model, project, event.Usage.Total, event.Usage.CacheableInput, event.Usage.CachedInput); err != nil {
					return err
				}
			}
			return nil
		})
}

func applyBatch[T any](
	ctx context.Context, r *Repository, scope entity.SessionIndexScope, projection entity.SessionIndexProjection,
	expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[T],
	key func(T) (entity.SessionRef, string), put func(*sql.Tx, T) error,
) error {
	return r.write(ctx, func(tx *sql.Tx) error {
		// BEGIN IMMEDIATE serializes the cursor check and update across processes.
		checkpoint, err := readCheckpoint(ctx, tx, scope, projection)
		if err != nil {
			return err
		}
		if checkpoint != expected {
			return ports.ErrIndexCursorConflict
		}
		// Projection names are fixed at the three private call sites above.
		table := string(projection)
		for _, ref := range batch.Removed {
			if err := validateRef(scope, ref); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE source=? AND store=? AND id=?`, scope.Source, scope.StoreID, ref.ID); err != nil {
				return err
			}
		}
		for _, row := range batch.Upserts {
			ref, revision := key(row)
			if err := validateRef(scope, ref); err != nil {
				return err
			}
			var current sql.NullString
			var forgotten bool
			err := tx.QueryRowContext(ctx, `SELECT
                (SELECT revision FROM `+table+` WHERE source=?1 AND store=?2 AND id=?3),
                EXISTS (SELECT 1 FROM forgotten WHERE source=?1 AND store=?2 AND id=?3)`,
				scope.Source, scope.StoreID, ref.ID).Scan(&current, &forgotten)
			if err != nil {
				return err
			}
			if forgotten || (current.Valid && current.String == revision) {
				continue
			}
			if err := put(tx, row); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO checkpoint (source, store, projection, cursor, complete, updated)
            VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (source, store, projection) DO UPDATE SET
            cursor=excluded.cursor, complete=(checkpoint.complete OR excluded.complete), updated=excluded.updated`,
			scope.Source, scope.StoreID, projection, batch.NextCursor, !batch.HasMore, time.Now().UnixNano())
		return err
	})
}

func (r *Repository) ForgetSessions(ctx context.Context, scope entity.SessionIndexScope, refs []entity.SessionRef) error {
	if len(refs) == 0 {
		return ctx.Err()
	}
	return r.write(ctx, func(tx *sql.Tx) error {
		for _, ref := range refs {
			if err := validateRef(scope, ref); err != nil {
				return err
			}
			// A batch read by another process before deletion must not restore these rows.
			_, err := tx.ExecContext(ctx, `WITH RECURSIVE tree(id) AS (
                VALUES (?3) UNION
                SELECT c.id FROM catalog c JOIN tree t ON t.id=c.parent_id
                WHERE c.source=?1 AND c.store=?2 AND c.parent_source=?1
            ) INSERT OR IGNORE INTO forgotten (source, store, id) SELECT ?1, ?2, id FROM tree`,
				scope.Source, scope.StoreID, ref.ID)
			if err != nil {
				return err
			}
		}
		for _, table := range []string{"token_usage", "transcript", "catalog"} {
			_, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE source=?1 AND store=?2 AND id IN
                (SELECT id FROM forgotten WHERE source=?1 AND store=?2)`, scope.Source, scope.StoreID)
			if err != nil {
				return err
			}
		}
		// Invalidate batches which may hold descendants we have not indexed.
		_, err := tx.ExecContext(ctx, `INSERT INTO scope_epoch (source, store, epoch) VALUES (?, ?, 1)
            ON CONFLICT (source, store) DO UPDATE SET epoch=epoch+1`, scope.Source, scope.StoreID)
		return err
	})
}

func validateRef(scope entity.SessionIndexScope, ref entity.SessionRef) error {
	if ref.Source != scope.Source || ref.ID == "" {
		return fmt.Errorf("session %q does not belong to index source %q", ref.ID, scope.Source)
	}
	return nil
}

func (r *Repository) write(ctx context.Context, apply func(*sql.Tx) error) error {
	db, err := r.open(ctx)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin session index write: %w", err)
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	return tx.Commit()
}
