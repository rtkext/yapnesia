package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

type ProviderSettingsRepository interface {
	LoadProviders(context.Context) (entity.ProviderSettings, error)
	SaveProvider(context.Context, entity.SessionSource, entity.ProviderPaths) error
}

type ProviderInspector interface {
	Inspect(context.Context, entity.SessionSource, entity.ProviderPaths) entity.ProviderInstallation
}
