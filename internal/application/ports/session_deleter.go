package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// SessionDeleter removes an existing main session through the provider's native
// operation. A nil error confirms removal of its persisted history, including
// spawned sessions. It must not infer the target from a working directory,
// accept ID prefixes, or redirect deletion of a subagent to its parent.
type SessionDeleter interface {
	Source() entity.SessionSource
	DeleteSession(ctx context.Context, id string) error
}
