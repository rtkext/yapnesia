package ports

import (
	"context"
	"errors"
	"yapnesia/internal/domain/entity"
)

var ErrSessionNotFound = errors.New("session not found")

// SessionRepository reads history for one agent, using that agent's native IDs.
// The adapter normalizes transcript entries before returning them: omit injected
// records, remove known context wrappers from mixed messages, and keep user text.
// Derived titles must not expose injected context.
type SessionRepository interface {
	Source() entity.SessionSource
	List(context.Context) ([]entity.SessionMetadata, error)
	Get(context.Context, string) (entity.SessionInspection, error)
	// Refresh reads the current inspection only if the previous revision is stale.
	// An unchanged inspection is reported as (nil, nil).
	Refresh(context.Context, string, string) (*entity.SessionInspection, error)
}

// LocatedSessionRepository can open a cataloged session without listing history.
// A locator is an untrusted hint and must be confined to the provider's store
// and verified against the native session ID.
type LocatedSessionRepository interface {
	GetLocated(ctx context.Context, id, locator string) (entity.SessionInspection, error)
}
