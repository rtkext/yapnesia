package ports

import (
	"ass/internal/domain/entity"
	"context"
	"time"
)

// SessionActivityRepository reports prompt activity without reading transcripts.
type SessionActivityRepository interface {
	Source() entity.SessionSource
	LastPromptAt(context.Context) time.Time
}
