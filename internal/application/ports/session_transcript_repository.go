package ports

import (
	"context"

	"ass/internal/domain/entity"
)

// SessionTranscriptRepository scans selected transcripts and may return matches with a partial error.
type SessionTranscriptRepository interface {
	Source() entity.SessionSource
	MatchTranscripts(context.Context, []string, func(entity.SessionEntry) bool) ([]string, error)
}
