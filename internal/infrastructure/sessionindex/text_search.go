package sessionindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

var _ ports.SessionTextSearchIndex = (*Repository)(nil)

// shortcut: scan transcripts over 1 MiB exactly; profile long-transcript searches before raising the cap.
const transcriptSearchByteLimit = 1 << 20

const transcriptSearchSchema = `
CREATE VIRTUAL TABLE IF NOT EXISTS transcript_trigram USING fts5(
    text, tokenize='trigram case_sensitive 1', content='', contentless_delete=1
);
CREATE TABLE IF NOT EXISTS transcript_search (
    rowid INTEGER PRIMARY KEY,
    source TEXT NOT NULL, store TEXT NOT NULL, id TEXT NOT NULL,
    revision TEXT NOT NULL, unicode_version TEXT NOT NULL,
    UNIQUE (source, store, id)
);
CREATE TRIGGER IF NOT EXISTS transcript_search_delete AFTER DELETE ON transcript_search
BEGIN
    DELETE FROM transcript_trigram WHERE rowid=old.rowid;
END;
CREATE TRIGGER IF NOT EXISTS transcript_search_remove AFTER DELETE ON transcript
BEGIN
    DELETE FROM transcript_search WHERE source=old.source AND store=old.store AND id=old.id;
END;
CREATE TRIGGER IF NOT EXISTS transcript_search_update AFTER UPDATE ON transcript
BEGIN
    DELETE FROM transcript_search WHERE source=old.source AND store=old.store AND id=old.id;
END;
CREATE TRIGGER IF NOT EXISTS transcript_search_insert AFTER INSERT ON transcript
BEGIN
    DELETE FROM transcript_search WHERE source=new.source AND store=new.store AND id=new.id;
END;
`

// Go's regexp (?i) uses SimpleFold orbits, not just lowercasing.
func foldSearchText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return '\n' // Keep text after NUL searchable by SQLite.
		}
		canonical := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			canonical = min(canonical, next)
		}
		return canonical
	}, text)
}

func appendSearchText(dst *strings.Builder, entry entity.SessionEntry) bool {
	if text, visible := transcript.MessageText(entry); visible {
		budget := transcriptSearchByteLimit - dst.Len() - 1
		if len(text) > budget {
			return false
		}
		folded := foldSearchText(text)
		if len(folded) > budget {
			return false
		}
		dst.WriteString(folded)
		dst.WriteByte('\n')
	}
	return true
}

func writeTranscriptSearch(ctx context.Context, tx *sql.Tx, scope entity.SessionIndexScope, id, revision, text string) error {
	// Delete explicitly rather than REPLACE so SQLite always fires the FTS cleanup trigger.
	if _, err := tx.ExecContext(ctx, `DELETE FROM transcript_search WHERE source=? AND store=? AND id=?`, scope.Source, scope.StoreID, id); err != nil {
		return err
	}
	var rowID int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO transcript_search (source, store, id, revision, unicode_version)
        VALUES (?, ?, ?, ?, ?) RETURNING rowid`, scope.Source, scope.StoreID, id, revision, unicode.Version).Scan(&rowID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO transcript_trigram (rowid, text) VALUES (?, ?)`, rowID, text)
	return err
}

func (r *Repository) MatchIndexedTranscriptsWithLiteral(ctx context.Context, scope entity.SessionIndexScope, ids []string, literal string, match func(entity.SessionEntry) bool) (hits, covered []string, err error) {
	if len(ids) == 0 {
		return nil, nil, ctx.Err()
	}
	if utf8.RuneCountInString(literal) < 3 || !utf8.ValidString(literal) || strings.ContainsRune(literal, 0) {
		return r.MatchIndexedTranscripts(ctx, scope, ids, match)
	}
	for _, id := range ids {
		if !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
			return r.MatchIndexedTranscripts(ctx, scope, ids, match)
		}
	}
	hits, covered, err = r.matchTrigram(ctx, scope, ids, literal, match)
	if err != nil && ctx.Err() == nil {
		return r.MatchIndexedTranscripts(ctx, scope, ids, match)
	}
	return hits, covered, err
}

func (r *Repository) matchTrigram(ctx context.Context, scope entity.SessionIndexScope, ids []string, literal string, match func(entity.SessionEntry) bool) (hits, covered []string, err error) {
	db, err := r.open(ctx)
	if err != nil {
		return nil, nil, err
	}
	candidates, err := json.Marshal(ids)
	if err != nil {
		return nil, nil, err
	}
	phrase := `"` + strings.ReplaceAll(foldSearchText(literal), `"`, `""`) + `"`
	// Coverage, proof and payload come from the same SQLite statement snapshot.
	// An INSERT trigger also clears the proof on older INSERT OR REPLACE writers.
	rows, err := db.QueryContext(ctx, `SELECT t.id, CASE WHEN p.rowid IS NULL OR p.rowid IN
			(SELECT rowid FROM transcript_trigram WHERE transcript_trigram MATCH ?1)
		THEN t.entries ELSE NULL END
		FROM json_each(?2) AS wanted CROSS JOIN transcript t
		LEFT JOIN transcript_search p ON p.source=t.source AND p.store=t.store AND p.id=t.id
			AND p.revision=t.revision AND p.unicode_version=?3
		WHERE t.source=?4 AND t.store=?5 AND t.id=wanted.value`,
		phrase, string(candidates), unicode.Version, scope.Source, scope.StoreID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var reader entryReader
	for rows.Next() {
		var id string
		var entries []byte
		if err := rows.Scan(&id, &entries); err != nil {
			return hits, covered, err
		}
		if entries != nil {
			found, err := reader.match(ctx, entries, match)
			if err != nil {
				return hits, covered, err
			}
			if found {
				hits = append(hits, id)
			}
		}
		covered = append(covered, id)
	}
	return hits, covered, rows.Err()
}

func (r *Repository) BackfillTranscriptSearch(ctx context.Context, scope entity.SessionIndexScope, after string, limit int) (last string, more bool, err error) {
	if limit <= 0 {
		return after, false, ctx.Err()
	}
	var count int
	last = after
	err = r.write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT t.id, t.revision, t.entries
			FROM transcript t LEFT JOIN transcript_search p
				ON p.source=t.source AND p.store=t.store AND p.id=t.id AND p.revision=t.revision AND p.unicode_version=?1
			WHERE t.source=?2 AND t.store=?3 AND t.id>?4 AND p.rowid IS NULL ORDER BY t.id LIMIT ?5`,
			unicode.Version, scope.Source, scope.StoreID, after, limit)
		if err != nil {
			return err
		}
		type replacement struct{ id, revision, text string }
		var pending []replacement
		var reader entryReader
		for rows.Next() {
			var row replacement
			var entries []byte
			if err := rows.Scan(&row.id, &row.revision, &entries); err != nil {
				rows.Close()
				return err
			}
			last = row.id
			count++
			var text strings.Builder
			complete := true
			if err := reader.visit(ctx, entries, func(entry entity.SessionEntry) bool {
				complete = appendSearchText(&text, entry)
				return !complete
			}); err == nil && complete {
				row.text = text.String()
				pending = append(pending, row)
			}
			// A damaged legacy snapshot never gains a proof.
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, row := range pending {
			if err := writeTranscriptSearch(ctx, tx, scope, row.id, row.revision, row.text); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return after, false, err
	}
	return last, count == limit, nil
}
