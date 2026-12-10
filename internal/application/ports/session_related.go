package ports

import (
	"context"
	"errors"

	"yapnesia/internal/domain/entity"
)

var ErrAmbiguousRelatedSession = errors.New("selected session ID exists in multiple configured stores")

// SessionRelatedRepository is an optional read over the local catalog. It
// bounds the result by limit and only considers the supplied scopes.
type SessionRelatedRepository interface {
	ReadRelated(ctx context.Context, scopes []entity.SessionIndexScope, ref entity.SessionRef, limit int) ([]entity.RelatedSession, error)
}
