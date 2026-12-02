package ports

import (
	"context"

	"ass/internal/domain/entity"
)

// QuotaRepository may return a historical observation alongside a live refresh error.
type QuotaRepository interface {
	Read(context.Context) (entity.QuotaSnapshot, error)
}
