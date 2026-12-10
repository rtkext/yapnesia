package usecases

import (
	"context"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

// Related reads one hop of relationships without synchronizing provider history.
func (u *SessionIndexUseCase) Related(ctx context.Context, ref entity.SessionRef, limit int) ([]entity.RelatedSession, error) {
	repository, ok := u.store.(ports.SessionRelatedRepository)
	if !ok || ref.ID == "" || len(u.catalogScopes[ref.Source]) == 0 {
		return nil, ctx.Err()
	}
	if limit <= 0 {
		limit = 20
	}
	var scopes []entity.SessionIndexScope
	for _, configured := range u.catalogScopes {
		scopes = append(scopes, configured...)
	}
	return repository.ReadRelated(ctx, scopes, ref, min(limit, 100))
}

// UnambiguousScope reports whether a client can use the unscoped session
// reference without selecting a different configured catalog or transcript.
func (u *SessionIndexUseCase) UnambiguousScope(scope entity.SessionIndexScope) bool {
	catalog, transcripts := u.catalogScopes[scope.Source], u.transcriptScopes[scope.Source]
	return len(catalog) == 1 && catalog[0] == scope &&
		(len(transcripts) == 0 || (len(transcripts) == 1 && transcripts[0] == scope))
}
