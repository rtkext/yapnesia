package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// SessionTranscriptRepository scans selected transcripts and may return matches with a partial error.
// The callback receives the same normalized entries as SessionRepository.Get;
// it must never see provider-specific preambles or injected context.
type SessionTranscriptRepository interface {
	Source() entity.SessionSource
	MatchTranscripts(context.Context, []string, func(entity.SessionEntry) bool) ([]string, error)
}
