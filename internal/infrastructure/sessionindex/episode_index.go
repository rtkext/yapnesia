package sessionindex

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

const episodeIndexVersion = 1

const episodeSchema = `
CREATE TABLE IF NOT EXISTS episode_snapshot (
    rowid INTEGER PRIMARY KEY,
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL,
    revision TEXT NOT NULL, version INTEGER NOT NULL,
    UNIQUE (source, store, id),
    FOREIGN KEY (source, store, id) REFERENCES transcript (source, store, id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS episode_queue (
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL, blocked INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (source, store, id),
    FOREIGN KEY (source, store, id) REFERENCES transcript (source, store, id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS episode_queue_ready ON episode_queue (source, store, blocked, id);
CREATE TABLE IF NOT EXISTS episode_seed (
    source TEXT NOT NULL, store TEXT NOT NULL, version INTEGER NOT NULL,
    cursor TEXT NOT NULL, complete INTEGER NOT NULL,
    PRIMARY KEY (source, store)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS episode (
    rowid INTEGER PRIMARY KEY, snapshot INTEGER NOT NULL, ordinal INTEGER NOT NULL,
    intent TEXT NOT NULL, completed INTEGER NOT NULL,
    UNIQUE (snapshot, ordinal),
    FOREIGN KEY (snapshot) REFERENCES episode_snapshot (rowid) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS episode_turn (
    rowid INTEGER PRIMARY KEY, episode INTEGER NOT NULL, ordinal INTEGER NOT NULL,
    UNIQUE (episode, ordinal),
    FOREIGN KEY (episode) REFERENCES episode (rowid) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS episode_chunk (
    rowid INTEGER PRIMARY KEY, turn INTEGER NOT NULL, ordinal INTEGER NOT NULL,
    entry INTEGER NOT NULL, start_byte INTEGER NOT NULL, end_byte INTEGER NOT NULL,
    kind TEXT NOT NULL, role TEXT NOT NULL, call_id TEXT NOT NULL, views INTEGER NOT NULL,
    UNIQUE (turn, ordinal),
    FOREIGN KEY (turn) REFERENCES episode_turn (rowid) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS episode_reference (
    chunk INTEGER NOT NULL, kind TEXT NOT NULL, value TEXT NOT NULL,
    PRIMARY KEY (chunk, kind, value),
    FOREIGN KEY (chunk) REFERENCES episode_chunk (rowid) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS episode_reference_value ON episode_reference (value, chunk);
CREATE VIRTUAL TABLE IF NOT EXISTS episode_fts USING fts5(
    text, tokenize='unicode61', content='', contentless_delete=1
);
CREATE TRIGGER IF NOT EXISTS episode_fts_cleanup AFTER DELETE ON episode_chunk
BEGIN
    DELETE FROM episode_fts WHERE rowid=old.rowid;
END;
CREATE TRIGGER IF NOT EXISTS episode_queue_insert AFTER INSERT ON transcript
BEGIN
    DELETE FROM episode_snapshot WHERE source=new.source AND store=new.store AND id=new.id;
    INSERT INTO episode_queue (source, store, id) VALUES (new.source, new.store, new.id)
        ON CONFLICT (source, store, id) DO UPDATE SET blocked=0;
END;
CREATE TRIGGER IF NOT EXISTS episode_queue_update AFTER UPDATE ON transcript
BEGIN
    DELETE FROM episode_snapshot WHERE source=old.source AND store=old.store AND id=old.id;
    INSERT INTO episode_queue (source, store, id) VALUES (new.source, new.store, new.id)
        ON CONFLICT (source, store, id) DO UPDATE SET blocked=0;
END;
`

const episodePendingJoin = `LEFT JOIN episode_snapshot p
    ON p.source=t.source AND p.store=t.store AND p.id=t.id AND p.revision=t.revision AND p.version=?`

func (r *Repository) BackfillEpisodes(ctx context.Context, scope entity.SessionIndexScope, limit int) (bool, error) {
	if limit <= 0 {
		return false, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return false, err
	}
	seeding, err := r.seedEpisodeQueue(ctx, db, scope, limit)
	if err != nil {
		return false, err
	}
	rows, err := db.QueryContext(ctx, `SELECT q.id, t.revision FROM episode_queue q
        JOIN transcript t USING (source, store, id)
        WHERE q.source=? AND q.store=? AND q.blocked=0 ORDER BY q.id LIMIT ?`, scope.Source, scope.StoreID, limit+1)
	if err != nil {
		return false, err
	}
	type snapshotKey struct{ id, revision string }
	var pending []snapshotKey
	for rows.Next() {
		var key snapshotKey
		if err := rows.Scan(&key.id, &key.revision); err != nil {
			rows.Close()
			return false, err
		}
		pending = append(pending, key)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	var reader entryReader
	var problems error
	for _, key := range pending[:min(limit, len(pending))] {
		var packed []byte
		err := db.QueryRowContext(ctx, `SELECT entries FROM transcript
            WHERE source=? AND store=? AND id=? AND revision=?`, scope.Source, scope.StoreID, key.id, key.revision).Scan(&packed)
		if errors.Is(err, sql.ErrNoRows) {
			continue // A concurrent replacement will be discovered on the next pass.
		}
		if err != nil {
			return false, err
		}
		var entries []entity.SessionEntry
		if err := reader.visit(ctx, packed, func(entry entity.SessionEntry) bool {
			entries = append(entries, entry)
			return false
		}); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			// The same immutable damaged bytes will not decode on retry. Keep
			// the scope partial, but don't let this ID starve the ready queue.
			_, blockErr := db.ExecContext(ctx, `UPDATE episode_queue SET blocked=1
                WHERE source=?1 AND store=?2 AND id=?3 AND EXISTS (
                    SELECT 1 FROM transcript WHERE source=?1 AND store=?2 AND id=?3 AND revision=?4
                )`, scope.Source, scope.StoreID, key.id, key.revision)
			if blockErr != nil {
				return false, blockErr
			}
			problems = errors.Join(problems, err)
			continue
		}
		episodes, err := transcript.BuildEpisodes(ctx, entries)
		if err != nil {
			return false, err
		}
		if err := r.publishEpisodes(ctx, scope, key.id, key.revision, episodes); err != nil {
			return false, err
		}
	}
	return seeding || len(pending) > limit, errors.Join(problems, ctx.Err())
}

func (r *Repository) seedEpisodeQueue(ctx context.Context, db *sql.DB, scope entity.SessionIndexScope, limit int) (bool, error) {
	const readySQL = `SELECT cursor, complete FROM episode_seed WHERE source=? AND store=? AND version=?`
	var cursor string
	var complete bool
	err := db.QueryRowContext(ctx, readySQL, scope.Source, scope.StoreID, episodeIndexVersion).Scan(&cursor, &complete)
	if err != nil && !errors.Is(err, sql.ErrNoRows) || complete {
		return false, err
	}
	var more bool
	err = r.write(ctx, func(tx *sql.Tx) error {
		cursor, complete = "", false
		err := tx.QueryRowContext(ctx, readySQL, scope.Source, scope.StoreID, episodeIndexVersion).Scan(&cursor, &complete)
		if err != nil && !errors.Is(err, sql.ErrNoRows) || complete {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM transcript
            WHERE source=? AND store=? AND id>? ORDER BY id LIMIT ?`,
			scope.Source, scope.StoreID, cursor, limit+1)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		more = len(ids) > limit
		for _, id := range ids[:min(len(ids), limit)] {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO episode_queue (source, store, id)
                SELECT t.source, t.store, t.id FROM transcript t `+episodePendingJoin+`
                WHERE t.source=? AND t.store=? AND t.id=? AND p.rowid IS NULL`,
				episodeIndexVersion, scope.Source, scope.StoreID, id); err != nil {
				return err
			}
			cursor = id
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO episode_seed (source, store, version, cursor, complete)
            VALUES (?, ?, ?, ?, ?) ON CONFLICT (source, store) DO UPDATE SET
            version=excluded.version, cursor=excluded.cursor, complete=excluded.complete`,
			scope.Source, scope.StoreID, episodeIndexVersion, cursor, !more)
		return err
	})
	return more, err
}

func (r *Repository) publishEpisodes(ctx context.Context, scope entity.SessionIndexScope, id, revision string, episodes []entity.Episode) error {
	return r.write(ctx, func(tx *sql.Tx) error {
		var ready bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM transcript t `+episodePendingJoin+`
            WHERE t.source=? AND t.store=? AND t.id=? AND t.revision=? AND p.rowid IS NULL)`,
			episodeIndexVersion, scope.Source, scope.StoreID, id, revision).Scan(&ready); err != nil || !ready {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM episode_snapshot WHERE source=? AND store=? AND id=?`, scope.Source, scope.StoreID, id); err != nil {
			return err
		}
		var snapshotID int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO episode_snapshot (source, store, id, revision, version)
            VALUES (?, ?, ?, ?, ?) RETURNING rowid`, scope.Source, scope.StoreID, id, revision, episodeIndexVersion).Scan(&snapshotID); err != nil {
			return err
		}
		for i, episode := range episodes {
			var episodeID int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO episode (snapshot, ordinal, intent, completed)
                VALUES (?, ?, ?, ?) RETURNING rowid`, snapshotID, i, episode.Intent, episode.Completed).Scan(&episodeID); err != nil {
				return err
			}
			for j, turn := range episode.Turns {
				var turnID int64
				if err := tx.QueryRowContext(ctx, `INSERT INTO episode_turn (episode, ordinal) VALUES (?, ?) RETURNING rowid`,
					episodeID, j).Scan(&turnID); err != nil {
					return err
				}
				for k, chunk := range turn.Chunks {
					if err := writeEpisodeChunk(ctx, tx, turnID, k, chunk); err != nil {
						return err
					}
				}
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM episode_queue WHERE source=? AND store=? AND id=?`, scope.Source, scope.StoreID, id)
		return err
	})
}

func writeEpisodeChunk(ctx context.Context, tx *sql.Tx, turn int64, ordinal int, chunk entity.EpisodeChunk) error {
	span := chunk.Span
	var chunkID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO episode_chunk
        (turn, ordinal, entry, start_byte, end_byte, kind, role, call_id, views)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING rowid`,
		turn, ordinal, span.Entry, span.Start, span.End, span.Kind, span.Role, span.CallID, chunk.Views).Scan(&chunkID); err != nil {
		return err
	}
	if chunk.Text != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO episode_fts (rowid, text) VALUES (?, ?)`,
			chunkID, strings.ReplaceAll(chunk.Text, "\x00", " ")); err != nil {
			return err
		}
	}
	for _, ref := range chunk.References {
		if _, err := tx.ExecContext(ctx, `INSERT INTO episode_reference (chunk, kind, value) VALUES (?, ?, ?)`, chunkID, ref.Kind, ref.Value); err != nil {
			return err
		}
	}
	return nil
}
