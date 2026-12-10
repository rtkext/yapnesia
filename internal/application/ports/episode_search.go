package ports

import (
	"context"
	"errors"

	"yapnesia/internal/domain/entity"
)

var ErrEpisodeEvidenceStale = errors.New("episode evidence no longer matches the indexed transcript")

type EpisodeSearchRepository interface {
	BackfillEpisodes(context.Context, entity.SessionIndexScope, int) (bool, error)
	EpisodeCandidates(context.Context, []entity.SessionIndexScope, string, int) (entity.EpisodeCandidateLists, error)
	ReadEpisodeEvidence(context.Context, entity.EpisodeAnchor) (string, error)
}
