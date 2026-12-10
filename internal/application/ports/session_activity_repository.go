package ports

import (
	"context"
	"time"
	"yapnesia/internal/domain/entity"
)

// SessionActivityRepository reports prompt activity without reading transcripts.
type SessionActivityRepository interface {
	Source() entity.SessionSource
	LastPromptAt(context.Context) time.Time
}
