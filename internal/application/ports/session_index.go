package ports

import (
	"context"
	"errors"
	"time"

	"yapnesia/internal/domain/entity"
)

// SessionCatalogIndexSource supplies metadata without requiring transcript or
// usage indexing. Read methods honor cancellation, use the positive limit to
// bound candidates examined (not just rows emitted), and advance the cursor
// when they report changes or more work.
type SessionCatalogIndexSource interface {
	IndexScope() entity.SessionIndexScope
	ReadCatalogBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error)
}

// SessionTranscriptIndexSource is an optional stream of the same normalized
// entries used by inspection and direct search. It follows the same batch rules.
type SessionTranscriptIndexSource interface {
	IndexScope() entity.SessionIndexScope
	ReadTranscriptBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error)
}

// SessionTokenUsageIndexSource is an optional stream of timestamped usage
// contributions. It follows the same batch rules and can include archived
// sessions that are not shown in the catalog.
type SessionTokenUsageIndexSource interface {
	IndexScope() entity.SessionIndexScope
	ReadTokenUsageBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error)
}

var ErrIndexCursorConflict = errors.New("session index cursor changed")

// SessionIndexCheckpoint separates the source's opaque cursor from the store's
// deletion epoch. A confirmed native delete invalidates in-flight batches for
// the scope, but does not force any projection to restart discovery.
type SessionIndexCheckpoint struct {
	Cursor entity.SessionIndexCursor
	Epoch  int64
}

// SessionIndexRepository persists changes and checkpoints. Each Apply atomically
// replaces or removes projections and updates its cursor. If the stored cursor
// or deletion epoch differs from expected, it returns ErrIndexCursorConflict
// without making changes.
type SessionIndexRepository interface {
	Checkpoint(ctx context.Context, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (SessionIndexCheckpoint, error)
	ApplyCatalogBatch(ctx context.Context, scope entity.SessionIndexScope, expected SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedSession]) error
	ApplyTranscriptBatch(ctx context.Context, scope entity.SessionIndexScope, expected SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTranscript]) error
	ApplyTokenUsageBatch(ctx context.Context, scope entity.SessionIndexScope, expected SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTokenUsage]) error
}

// SessionIndexProgress records whether at least one pass completed successfully.
type SessionIndexProgress struct {
	Complete  bool
	UpdatedAt time.Time
}

// SessionIndexStore is the disposable read model, scoped to configured stores.
// A nil session or inspection is a cache miss, not proof of deletion.
type SessionIndexStore interface {
	SessionIndexRepository
	// ListCatalog returns newest activity first with deterministic ties; a non-positive limit reads all rows.
	ListCatalog(ctx context.Context, scopes []entity.SessionIndexScope, limit int) ([]entity.IndexedSession, error)
	ReadCatalogSession(ctx context.Context, scope entity.SessionIndexScope, ref entity.SessionRef) (*entity.IndexedSession, error)
	// ReadInspection returns the provider’s direct refresh revision, not the catalog revision.
	ReadInspection(ctx context.Context, scope entity.SessionIndexScope, ref entity.SessionRef) (*entity.SessionInspection, error)
	// Covered contains indexed IDs even when the transcript is empty or did not match.
	MatchIndexedTranscripts(ctx context.Context, scope entity.SessionIndexScope, ids []string, match func(entity.SessionEntry) bool) (hits, covered []string, err error)
	ReadIndexedUsage(ctx context.Context, scopes []entity.SessionIndexScope, since, until time.Time) (entity.TokenUsageTotals, error)
	Progress(ctx context.Context, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (SessionIndexProgress, error)
	// ForgetSessions removes cached projections after a confirmed native delete.
	ForgetSessions(ctx context.Context, scope entity.SessionIndexScope, refs []entity.SessionRef) error
}
