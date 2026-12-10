package antigravity

import (
	"context"
	"errors"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/indexfeed"
)

func (r *Repository) IndexScope() entity.SessionIndexScope {
	scope := indexfeed.Scope(r.source, r.home)
	if r.cliHome != "" {
		scope.StoreID += ":" + indexfeed.Scope(r.source, r.cliHome).StoreID
	}
	return scope
}

type indexCursor struct {
	After []byte // Preserve even a malformed UTF-8 SQLite key when skipping it.
	Pass  uint64
	Done  bool
}

func (r *Repository) ReadCatalogBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	return readIndexBatch(ctx, r, entity.SessionIndexCatalog, cursor, limit, func(_ *catalog, e catalogEntry) (entity.IndexedSession, bool, error) {
		return entity.IndexedSession{Metadata: e.metadata, Locator: e.artifact.path, Revision: e.revision}, true, nil
	})
}

func (r *Repository) ReadTranscriptBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return readIndexBatch(ctx, r, entity.SessionIndexTranscript, cursor, limit, func(c *catalog, e catalogEntry) (entity.IndexedTranscript, bool, error) {
		if !e.artifact.transcript {
			return entity.IndexedTranscript{}, false, nil
		}
		result, err := inspect(ctx, c, e, true)
		return entity.IndexedTranscript{Ref: e.metadata.Ref, Revision: result.Revision, Entries: result.Entries}, true, err
	})
}

func readIndexBatch[T any](
	ctx context.Context,
	r *Repository,
	projection entity.SessionIndexProjection,
	cursor entity.SessionIndexCursor,
	limit int,
	project func(*catalog, catalogEntry) (T, bool, error),
) (entity.SessionIndexBatch[T], error) {
	unchanged := entity.SessionIndexBatch[T]{NextCursor: cursor}
	if limit <= 0 {
		return unchanged, errors.New("session index batch limit must be positive")
	}
	scope := r.IndexScope()
	pos, err := indexfeed.DecodeCursor[indexCursor](cursor, scope, projection)
	if err != nil {
		return unchanged, err
	}
	c, err := r.openCatalog(ctx)
	if err != nil || c == nil {
		return unchanged, err
	}
	defer c.close()
	newPass := cursor == "" || pos.Done
	if newPass {
		pos = indexCursor{Pass: pos.Pass + 1}
	}
	// A zero cursor includes even invalid IDs, which still count toward the batch limit.
	query := selectSummaries + " WHERE conversation_id IS NOT NULL ORDER BY conversation_id LIMIT ?"
	args := []any{limit}
	if !newPass {
		query = selectSummaries + " WHERE conversation_id > ? ORDER BY conversation_id LIMIT ?"
		args = []any{string(pos.After), limit}
	}
	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return unchanged, err
	}
	defer rows.Close()

	var batch entity.SessionIndexBatch[T]
	examined := 0
	for rows.Next() {
		var s summary
		if err := s.scan(rows); err != nil {
			return unchanged, err
		}
		examined++
		pos.After = []byte(s.id)
		e, found, err := r.entry(ctx, c, s)
		if err != nil {
			return unchanged, err
		}
		if !found {
			continue
		}
		item, emit, err := project(c, e)
		if err != nil {
			return unchanged, err
		}
		if emit {
			batch.Upserts = append(batch.Upserts, item)
		}
	}
	if err := errors.Join(rows.Err(), ctx.Err()); err != nil {
		return unchanged, err
	}
	batch.HasMore = examined == limit
	pos.Done = !batch.HasMore
	batch.NextCursor, err = indexfeed.EncodeCursor(scope, projection, pos)
	if err != nil {
		return unchanged, err
	}
	return batch, nil
}
