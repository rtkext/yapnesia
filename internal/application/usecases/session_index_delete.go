package usecases

import (
	"context"
	"errors"

	"yapnesia/internal/domain/entity"
)

// Forget removes derived data only after the provider confirms native deletion.
func (u *SessionIndexUseCase) Forget(ctx context.Context, refs []entity.SessionRef) error {
	groups := make(map[entity.SessionSource][]entity.SessionRef)
	for _, ref := range refs {
		groups[ref.Source] = append(groups[ref.Source], ref)
	}
	var issues error
	for source, refs := range groups {
		for _, scope := range u.catalogScopes[source] {
			issues = errors.Join(issues, u.store.ForgetSessions(ctx, scope, refs))
		}
	}
	return issues
}
