package ports

import (
	"ass/internal/domain/entity"
	"context"
	"errors"
)

var ErrSessionNotFound = errors.New("session not found")

// SessionRepository reads history for one agent, using that agent's native IDs.
type SessionRepository interface {
	Source() entity.SessionSource
	List(context.Context) ([]entity.SessionMetadata, error)
	Get(context.Context, string) (entity.SessionInspection, error)
	// Refresh reads the current inspection only if the previous revision is stale.
	// An unchanged inspection is reported as (nil, nil).
	Refresh(context.Context, string, string) (*entity.SessionInspection, error)
}
