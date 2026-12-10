package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// SessionTextSearchIndex can skip covered transcripts that lack a mandatory
// literal. The exact matcher must only match normalized visible MessageText.
type SessionTextSearchIndex interface {
	MatchIndexedTranscriptsWithLiteral(ctx context.Context, scope entity.SessionIndexScope, ids []string, literal string, match func(entity.SessionEntry) bool) (hits, covered []string, err error)
	BackfillTranscriptSearch(ctx context.Context, scope entity.SessionIndexScope, after string, limit int) (last string, more bool, err error)
}
