package usecases

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type DeleteSessionUseCase struct {
	providers map[entity.SessionSource]ports.SessionDeleter
}

func NewDeleteSessionUseCase(providers []ports.SessionDeleter) (DeleteSessionUseCase, error) {
	indexed := make(map[entity.SessionSource]ports.SessionDeleter, len(providers))
	for _, provider := range providers {
		source := provider.Source()
		if _, exists := indexed[source]; exists || source == "" {
			return DeleteSessionUseCase{}, fmt.Errorf("invalid or duplicate session deleter for %q", source)
		}
		indexed[source] = provider
	}
	return DeleteSessionUseCase{providers: indexed}, nil
}

func (u DeleteSessionUseCase) Check(session entity.SessionMetadata) error {
	if session.IsSubagent || session.ParentRef.ID != "" {
		return errors.New("delete is only available for main sessions")
	}
	id := session.Ref.ID
	if id == "" || strings.HasPrefix(id, "-") || strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return errors.New("invalid session ID")
	}
	if _, ok := u.providers[session.Ref.Source]; !ok {
		return fmt.Errorf("delete is not supported for %q", session.Ref.Source)
	}
	return nil
}

func (u DeleteSessionUseCase) Execute(ctx context.Context, session entity.SessionMetadata) error {
	if err := u.Check(session); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return u.providers[session.Ref.Source].DeleteSession(ctx, session.Ref.ID)
}
