package ports

import (
	"context"

	"ass/internal/domain/entity"
)

type OpenRouterFundsRepository interface {
	Kind() entity.OpenRouterKeyKind
	Read(context.Context) (entity.OpenRouterFunds, error)
}
