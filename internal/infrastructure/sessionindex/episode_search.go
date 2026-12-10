package sessionindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

var _ ports.EpisodeSearchRepository = (*Repository)(nil)

var episodeWords = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)

const episodeCandidateJoins = `JOIN episode_turn u ON u.rowid=h.turn
    JOIN episode e ON e.rowid=u.episode JOIN episode_snapshot s ON s.rowid=e.snapshot
    JOIN configured q ON q.source=s.source AND q.store=s.store
    JOIN transcript t ON t.source=s.source AND t.store=s.store AND t.id=s.id AND t.revision=s.revision
    JOIN catalog c ON c.source=s.source AND c.store=s.store AND c.id=s.id`

const episodeRankedCandidates = `
    SELECT source, store, id, revision, episode, turn, entry, start_byte, end_byte, kind, role, call_id,
           intent, completed, title, activity_sec, activity_nsec,
           (SELECT b.entry FROM episode_turn v JOIN episode_chunk b ON b.turn=v.rowid
            WHERE v.episode=episode_row ORDER BY v.ordinal, b.ordinal LIMIT 1),
           (SELECT b.entry FROM episode_turn v JOIN episode_chunk b ON b.turn=v.rowid
            WHERE v.episode=episode_row ORDER BY v.ordinal DESC, b.ordinal DESC LIMIT 1)
    FROM (
        SELECT matches.*,
               row_number() OVER (PARTITION BY source, store, id, episode ORDER BY weight, turn, entry, start_byte) AS best
        FROM matches
    )
    WHERE best=1
    ORDER BY weight, source, store, id, episode
    LIMIT ?`

const episodeCandidateColumns = `s.source, s.store, s.id, s.revision, e.ordinal AS episode, u.ordinal AS turn,
    h.entry, h.start_byte, h.end_byte, h.kind, h.role, h.call_id, e.intent, e.completed,
    coalesce(json_extract(CAST(c.metadata AS TEXT), '$.Title'), '') AS title,
    c.activity_sec, c.activity_nsec, e.rowid AS episode_row`

func (r *Repository) EpisodeCandidates(ctx context.Context, scopes []entity.SessionIndexScope, query string, limit int) (entity.EpisodeCandidateLists, error) {
	var out entity.EpisodeCandidateLists
	scopes = uniqueScopes(scopes)
	if len(scopes) == 0 || limit <= 0 {
		return out, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return out, err
	}
	var values []string
	var args []any
	for _, scope := range scopes {
		values = append(values, "(?, ?)")
		args = append(args, scope.Source, scope.StoreID)
	}
	prefix := `WITH configured(source, store) AS (VALUES ` + strings.Join(values, ", ") + `)`
	err = db.QueryRowContext(ctx, prefix+` SELECT EXISTS (
        SELECT 1 FROM configured q WHERE EXISTS (
            SELECT 1 FROM episode_queue WHERE source=q.source AND store=q.store
        ) OR (NOT EXISTS (
            SELECT 1 FROM episode_seed WHERE source=q.source AND store=q.store AND version=? AND complete=1
        ) AND EXISTS (
            SELECT 1 FROM transcript WHERE source=q.source AND store=q.store
        )))`, append(slices.Clone(args), episodeIndexVersion)...).Scan(&out.Pending)
	if err != nil {
		return out, err
	}
	words := episodeWords.FindAllString(query, 24)
	for i := range words {
		words[i] = `"` + words[i] + `"`
	}
	if len(words) > 0 {
		querySQL := prefix + `, matches AS MATERIALIZED (
            SELECT episode_fts.rank AS weight, ` + episodeCandidateColumns + `
            FROM episode_fts JOIN episode_chunk h ON h.rowid=episode_fts.rowid ` + episodeCandidateJoins + `
            WHERE s.version=? AND episode_fts MATCH ?
        )` + episodeRankedCandidates
		out.Lexical, err = readEpisodeCandidates(ctx, db, querySQL,
			append(slices.Clone(args), episodeIndexVersion, strings.Join(words, " OR "), limit))
		if err != nil {
			return out, err
		}
	}
	keys, err := json.Marshal(transcript.EpisodeQueryReferences(query))
	if err != nil {
		return out, err
	}
	querySQL := prefix + `, matches AS (
        SELECT CASE WHEN x.value=? THEN 0 WHEN x.kind='file' THEN 1 ELSE 2 END AS weight, ` + episodeCandidateColumns + `
        FROM json_each(?) keys JOIN episode_reference x ON keys.value=x.value
        JOIN episode_chunk h ON h.rowid=x.chunk ` + episodeCandidateJoins + `
        WHERE s.version=?
    )` + episodeRankedCandidates
	out.Structural, err = readEpisodeCandidates(ctx, db, querySQL,
		append(args, strings.TrimSpace(query), string(keys), episodeIndexVersion, limit))
	return out, err
}

func readEpisodeCandidates(ctx context.Context, db *sql.DB, query string, args []any) ([]entity.EpisodeHit, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []entity.EpisodeHit
	for rows.Next() {
		var hit entity.EpisodeHit
		var sec, nsec int64
		a := &hit.Anchor
		if err := rows.Scan(&a.Scope.Source, &a.Scope.StoreID, &a.SessionID, &a.Revision, &a.Episode, &a.Turn,
			&a.Span.Entry, &a.Span.Start, &a.Span.End, &a.Span.Kind, &a.Span.Role, &a.Span.CallID,
			&hit.Intent, &hit.Completed, &hit.SessionTitle, &sec, &nsec, &hit.FirstEntry, &hit.LastEntry); err != nil {
			return nil, err
		}
		hit.Activity = time.Unix(sec, nsec).UTC()
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}

func (r *Repository) ReadEpisodeEvidence(ctx context.Context, anchor entity.EpisodeAnchor) (string, error) {
	db, err := r.open(ctx)
	if err != nil {
		return "", err
	}
	var packed []byte
	err = db.QueryRowContext(ctx, `SELECT t.entries FROM transcript t JOIN catalog c USING (source, store, id)
        WHERE t.source=? AND t.store=? AND t.id=? AND t.revision=?`,
		anchor.Scope.Source, anchor.Scope.StoreID, anchor.SessionID, anchor.Revision).Scan(&packed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ports.ErrEpisodeEvidenceStale
	}
	if err != nil {
		return "", err
	}
	var reader entryReader
	var text string
	var found bool
	ordinal := 0
	err = reader.visit(ctx, packed, func(entry entity.SessionEntry) bool {
		if ordinal == anchor.Span.Entry {
			text, found = transcript.EpisodeSpanText(entry, anchor.Span)
			return true
		}
		ordinal++
		return false
	})
	if err != nil {
		return "", err
	}
	if !found {
		return "", ports.ErrEpisodeEvidenceStale
	}
	return text, nil
}
