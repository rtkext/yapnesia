package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

type OpenRouterKeySource uint8

const (
	OpenRouterKeyUnset OpenRouterKeySource = iota
	OpenRouterKeyEnvironment
	OpenRouterKeySaved
)

type OpenRouterKeyStatus struct {
	Source OpenRouterKeySource
	Kind   entity.OpenRouterKeyKind
}

// OpenRouterKeySettings edits a local override without exposing the saved key.
type OpenRouterKeySettings interface {
	Status(context.Context) (OpenRouterKeyStatus, error)
	// Save removes a blank override and returns the effective reader for this process.
	Save(context.Context, entity.OpenRouterKeyKind, string) (OpenRouterKeyStatus, OpenRouterFundsRepository, error)
}
