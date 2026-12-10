package usecases

import (
	"context"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

const promptActivityWindow = 15 * time.Minute

type SessionActivityUseCase struct {
	repositories []ports.SessionActivityRepository
}

func NewSessionActivityUseCase(repos []ports.SessionActivityRepository) SessionActivityUseCase {
	return SessionActivityUseCase{repos}
}
func (u SessionActivityUseCase) LastPromptAt(ctx context.Context, source entity.SessionSource) time.Time {
	for _, repo := range u.repositories {
		if repo.Source() == source && ctx.Err() == nil {
			return repo.LastPromptAt(ctx)
		}
	}
	return time.Time{}
}

func (u SessionActivityUseCase) Active(ctx context.Context, source entity.SessionSource) bool {
	return recentPrompt(u.LastPromptAt(ctx, source), time.Now())
}

func recentPrompt(at, now time.Time) bool {
	return !at.IsZero() && !at.After(now) && now.Sub(at) <= promptActivityWindow
}
