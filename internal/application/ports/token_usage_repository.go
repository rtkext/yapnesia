package ports

import (
	"context"
	"time"

	"yapnesia/internal/domain/entity"
)

type TokenUsageRepository interface {
	Source() entity.SessionSource
	ReadTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error)
}
