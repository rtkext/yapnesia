package opencode

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/indexfeed"
)

func (r *SessionRepository) IndexScope() entity.SessionIndexScope {
	path := r.path
	if path == "" {
		path = r.legacyRoot
	}
	scope := indexfeed.Scope(r.Source(), path)
	if r.path != "" && r.legacyRoot != "" {
		scope.StoreID += ":" + indexfeed.Scope(r.Source(), r.legacyRoot).StoreID
	}
	return scope
}

type indexPosition struct {
	Schema          sqliteSchema
	Pass            uint64
	Exhausted       bool
	After           string
	Project         string
	AncestorProject string
	AncestorIDs     []string
	Owners          map[string]legacyIndexOwner `json:",omitempty"`
}

type indexCandidate struct {
	db     querier
	schema sqliteSchema
	table  string
	id     string

	root     *os.Root
	session  legacySession
	ancestor bool
}

func (c indexCandidate) ref() entity.SessionRef {
	return entity.SessionRef{Source: entity.SessionSourceOpenCode, ID: c.id}
}

func (r *SessionRepository) ReadCatalogBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	return readIndexPage(ctx, r, cursor, limit, entity.SessionIndexCatalog, indexCatalog)
}

func (r *SessionRepository) ReadTranscriptBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return readIndexPage(ctx, r, cursor, limit, entity.SessionIndexTranscript, indexTranscript)
}

func (r *SessionRepository) ReadTokenUsageBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
	return readIndexPage(ctx, r, cursor, limit, entity.SessionIndexTokenUsage, indexTokenUsage)
}

func readIndexPage[T any](ctx context.Context, r *SessionRepository, cursor entity.SessionIndexCursor, limit int, projection entity.SessionIndexProjection, read func(context.Context, indexCandidate) (*T, error)) (entity.SessionIndexBatch[T], error) {
	var batch entity.SessionIndexBatch[T]
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	if limit <= 0 {
		return batch, errors.New("OpenCode index page limit must be positive")
	}
	scope := r.IndexScope()
	pos, err := indexfeed.DecodeCursor[indexPosition](cursor, scope, projection)
	if err != nil {
		return batch, err
	}
	db, schema, err := r.openHistory(ctx)
	if err != nil {
		return batch, err
	}
	if db != nil {
		defer db.Close()
	}
	if pos.Exhausted || pos.Schema != schema {
		pos = indexPosition{Schema: schema, Pass: pos.Pass + 1}
	}
	seen := make(map[string]bool)
	visit := func(c indexCandidate) (bool, error) {
		if seen[c.id] {
			return false, nil
		}
		row, err := read(ctx, c)
		if err != nil || row == nil {
			return false, err
		}
		seen[c.id] = true
		batch.Upserts = append(batch.Upserts, *row)
		return true, nil
	}
	switch schema {
	case sqliteLegacy:
		batch.HasMore, err = r.walkLegacyIndexPage(ctx, &pos, limit, projection == entity.SessionIndexCatalog, visit)
	case sqliteV1, sqliteV2:
		batch.HasMore, err = walkSQLiteIndexPage(ctx, db, &pos, limit, visit)
	}
	if err != nil {
		return entity.SessionIndexBatch[T]{}, err
	}
	if err := ctx.Err(); err != nil {
		return entity.SessionIndexBatch[T]{}, err
	}
	pos.Exhausted = !batch.HasMore
	if pos.Exhausted {
		pos.Owners = nil
	}
	batch.NextCursor, err = indexfeed.EncodeCursor(scope, projection, pos)
	return batch, err
}

func walkSQLiteIndexPage(ctx context.Context, db *sql.DB, pos *indexPosition, limit int, visit func(indexCandidate) (bool, error)) (bool, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	table := "session_v2"
	if pos.Schema == sqliteV1 {
		table = "session"
	}
	// Page native IDs before evaluating visibility or reading projections.
	rows, err := tx.QueryContext(ctx, "SELECT id FROM "+table+" WHERE id>? ORDER BY id LIMIT ?", pos.After, limit)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if _, err := visit(indexCandidate{db: tx, schema: pos.Schema, table: table, id: id}); err != nil {
			return false, err
		}
		pos.After = id
	}
	return len(ids) == limit, nil
}

func indexCatalog(ctx context.Context, c indexCandidate) (*entity.IndexedSession, error) {
	var meta entity.SessionMetadata
	if c.root != nil {
		messages, err := readLegacyMessages(ctx, c.root, c.id, legacyLenient)
		if err != nil {
			return nil, err
		}
		view, visible, err := describeLegacy(ctx, c.root, c.session, messages, false, legacyLenient)
		if err != nil || !visible && !c.ancestor {
			return nil, err
		}
		meta = view.Metadata
		if !visible {
			meta = c.session.metadata()
		}
	} else {
		columns, visible := sessionColumns, hasTranscript
		if c.schema == sqliteV1 {
			columns, visible = v1SessionColumns, v1HasTranscript
		}
		var row sessionRow
		var shown bool
		query := "SELECT " + columns + "," + visible + " FROM " + c.table + " s WHERE s.id=?"
		if err := row.scan(c.db.QueryRowContext(ctx, query, c.id), &shown); err != nil {
			return nil, err
		}
		if !shown {
			// A session without its own user/assistant records is still visible
			// when it is a parent of visible work. Start at this candidate only.
			query := "WITH RECURSIVE children(id) AS (" +
				"SELECT id FROM " + c.table + " WHERE parent_id=? UNION " +
				"SELECT s.id FROM " + c.table + " s JOIN children c ON s.parent_id=c.id) " +
				"SELECT EXISTS(SELECT 1 FROM children c JOIN " + c.table + " s ON s.id=c.id WHERE " + visible + ")"
			if err := c.db.QueryRowContext(ctx, query, c.id).Scan(&shown); err != nil || !shown {
				return nil, err
			}
		}
		meta = row.metadata()
		if c.schema == sqliteV1 && meta.Title == "" {
			var err error
			meta.Title, err = firstV1Title(ctx, c.db, c.id)
			if err != nil {
				return nil, err
			}
		}
	}
	revision, err := indexRevision(meta)
	return &entity.IndexedSession{Metadata: meta, Locator: c.id, Revision: revision}, err
}

func indexTranscript(ctx context.Context, c indexCandidate) (*entity.IndexedTranscript, error) {
	out := &entity.IndexedTranscript{Ref: c.ref()}
	if c.root != nil {
		messages, err := readLegacyMessages(ctx, c.root, c.id, legacyStrict)
		if err != nil {
			return nil, err
		}
		view, _, err := describeLegacy(ctx, c.root, c.session, messages, true, legacyStrict)
		out.Entries, out.Revision = view.Entries, view.Revision
		return out, err
	}
	query, partTable, err := transcriptQuery(ctx, c.db, c.schema)
	if err != nil {
		return nil, err
	}
	var updated int64
	if err := c.db.QueryRowContext(ctx, "SELECT time_updated FROM "+c.table+" WHERE id=?", c.id).Scan(&updated); err != nil {
		return nil, err
	}
	out.Revision, err = sqliteRevision(ctx, c.db, c.schema, c.id, updated, partTable)
	if err != nil {
		return nil, err
	}
	_, err = walkTranscript(ctx, c.db, c.id, query, func(entry entity.SessionEntry) bool {
		out.Entries = append(out.Entries, entry)
		return true
	})
	return out, err
}

func indexTokenUsage(ctx context.Context, c indexCandidate) (*entity.IndexedTokenUsage, error) {
	out := &entity.IndexedTokenUsage{Ref: c.ref()}
	var invalid int
	add := func(schema sqliteSchema, at int64, model, project string, raw []byte) {
		count, ok := historicalTokens(raw, schema)
		if !ok {
			invalid++
		} else if count.Total > 0 {
			out.Events = append(out.Events, entity.TokenUsageEvent{At: millis(at), Model: model, Project: project, Usage: count})
		}
	}
	if c.root != nil {
		messages, err := readLegacyMessages(ctx, c.root, c.id, legacyStrict)
		if err != nil {
			return nil, err
		}
		err = walkLegacyTokens(ctx, c.root, c.session, messages, millis(0), millis(math.MaxInt64), legacyStrict, func(m legacyMessage, at int64, raw []byte) {
			add(sqliteV1, at, m.model(), c.session.Directory, raw)
		})
		if err != nil {
			return nil, err
		}
	} else {
		filter := " AND s.id=?"
		query := tokenUsageV2Candidates + filter + tokenUsageV2Rows +
			"SELECT " + tokenUsageV2Columns + ",at FROM usage WHERE at>0 ORDER BY at,id"
		if c.schema == sqliteV1 {
			query = tokenUsageV1Candidates + filter + tokenUsageV1Parts +
				"SELECT " + tokenUsageV1Columns + ",at FROM usage WHERE at>0 ORDER BY at,id,part_id"
		}
		rows, err := c.db.QueryContext(ctx, query, c.id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var provider, model, project string
			var raw []byte
			var at int64
			if err := rows.Scan(&project, &provider, &model, &raw, &at); err != nil {
				return nil, err
			}
			add(c.schema, at, usageModel(provider, model), project, raw)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if invalid > 0 {
		return nil, fmt.Errorf("OpenCode session %s has %d invalid token records", c.id, invalid)
	}
	var err error
	out.Revision, err = indexRevision(out.Events)
	return out, err
}

func indexRevision(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
