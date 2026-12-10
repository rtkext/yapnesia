package usecases

import (
	"context"
	"errors"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

const sessionUsageWindow = 5 * time.Minute

type SessionUsageUseCase struct {
	repositories []ports.SessionUsageRepository
}

func NewSessionUsageUseCase(repositories []ports.SessionUsageRepository) SessionUsageUseCase {
	return SessionUsageUseCase{repositories}
}

func (u SessionUsageUseCase) Execute(ctx context.Context) ([]entity.SessionUsage, error) {
	now := time.Now()
	var rows []entity.SessionUsage
	var err error
	for _, repository := range u.repositories {
		if ctx.Err() != nil {
			return rows, ctx.Err()
		}
		result, readErr := repository.RecentSessionUsage(ctx, now.Add(-sessionUsageWindow), now)
		rows = append(rows, result...)
		err = errors.Join(err, readErr)
	}
	return rows, err
}
