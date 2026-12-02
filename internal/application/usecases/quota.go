package usecases

import (
	"context"

	"ass/internal/application/ports"
	"ass/internal/domain/entity"
)

type QuotaGetterUseCase interface {
	Execute(context.Context) (entity.QuotaSnapshot, error)
}

type quotaGetter struct{ repository ports.QuotaRepository }

func NewQuotaGetterUseCase(repository ports.QuotaRepository) QuotaGetterUseCase {
	return quotaGetter{repository: repository}
}

func (g quotaGetter) Execute(ctx context.Context) (entity.QuotaSnapshot, error) {
	return g.repository.Read(ctx)
}
