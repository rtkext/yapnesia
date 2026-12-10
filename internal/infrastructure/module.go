package infrastructure

import (
	"ass/config"
	"ass/internal/application/ports"
	"ass/internal/infrastructure/codex"
	"ass/internal/infrastructure/settings"

	"go.uber.org/fx"
)

var Module = fx.Module("infrastructure",
	codex.Module,
	fx.Provide(
		func() ports.SettingsRepository { return settings.Repository{} },
		config.Load,
		newLogger,
	),
)
