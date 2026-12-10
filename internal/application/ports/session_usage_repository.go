package ports

import (
	"context"
	"time"

	"yapnesia/internal/domain/entity"
)

// SessionUsageRepository measures recent throughput from one agent's local logs.
type SessionUsageRepository interface {
	RecentSessionUsage(ctx context.Context, since, now time.Time) ([]entity.SessionUsage, error)
}
