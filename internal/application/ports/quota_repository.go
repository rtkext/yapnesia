package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// QuotaRepository may return a historical observation alongside a live refresh error.
type QuotaRepository interface {
	Read(context.Context) (entity.QuotaSnapshot, error)
}

// QuotaProvider registers one account capability, independent of history adapters.
type QuotaProvider struct {
	Source entity.SessionSource
	Reader QuotaRepository
}
