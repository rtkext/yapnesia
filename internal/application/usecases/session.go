package usecases

import (
	"context"
	"errors"
	"fmt"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

var ErrUnsupportedSessionSource = errors.New("unsupported session source")

type SessionGetterUseCase interface {
	Execute(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error)
}

type SessionInspectorUseCase interface {
	Execute(context.Context, entity.SessionRef) (entity.SessionInspection, error)
	Refresh(context.Context, entity.SessionRef, string) (*entity.SessionInspection, error)
}

type sessionRepositories map[entity.SessionSource]ports.SessionRepository

func indexRepositories(repos []ports.SessionRepository) (sessionRepositories, error) {
	indexed := make(sessionRepositories, len(repos))
	for _, repo := range repos {
		source := repo.Source()
		if _, exists := indexed[source]; exists {
			return nil, fmt.Errorf("duplicate session repository for %q", source)
		}
		indexed[source] = repo
	}
	return indexed, nil
}

func (r sessionRepositories) get(source entity.SessionSource) (ports.SessionRepository, error) {
	repo, ok := r[source]
	if source == "" || !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedSessionSource, source)
	}
	return repo, nil
}

type sessionGetter struct{ repos sessionRepositories }

func NewSessionGetterUseCase(repos []ports.SessionRepository) (SessionGetterUseCase, error) {
	indexed, err := indexRepositories(repos)
	if err != nil {
		return nil, err
	}
	return sessionGetter{repos: indexed}, nil
}

func (g sessionGetter) Execute(ctx context.Context, source entity.SessionSource) ([]entity.SessionMetadata, error) {
	repo, err := g.repos.get(source)
	if err != nil {
		return nil, err
	}
	return repo.List(ctx)
}

type sessionInspector struct{ repos sessionRepositories }

func NewSessionInspectorUseCase(repos []ports.SessionRepository) (SessionInspectorUseCase, error) {
	indexed, err := indexRepositories(repos)
	if err != nil {
		return nil, err
	}
	return sessionInspector{repos: indexed}, nil
}

func (i sessionInspector) Execute(ctx context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
	repo, err := i.repos.get(ref.Source)
	if err != nil {
		return entity.SessionInspection{}, err
	}
	return repo.Get(ctx, ref.ID)
}

func (i sessionInspector) ExecuteLocated(ctx context.Context, ref entity.SessionRef, locator string) (entity.SessionInspection, error) {
	repo, err := i.repos.get(ref.Source)
	if err != nil {
		return entity.SessionInspection{}, err
	}
	if located, ok := repo.(ports.LocatedSessionRepository); ok && locator != "" {
		inspection, err := located.GetLocated(ctx, ref.ID, locator)
		if err == nil {
			return inspection, nil
		}
		if ctx.Err() != nil {
			return entity.SessionInspection{}, ctx.Err()
		}
	}
	return repo.Get(ctx, ref.ID)
}

func (i sessionInspector) Refresh(ctx context.Context, ref entity.SessionRef, revision string) (*entity.SessionInspection, error) {
	repo, err := i.repos.get(ref.Source)
	if err != nil {
		return nil, err
	}
	return repo.Refresh(ctx, ref.ID, revision)
}
