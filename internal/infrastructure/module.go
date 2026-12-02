package infrastructure

import (
	"ass/config"
	"ass/internal/application/ports"
	"ass/internal/infrastructure/codex"
	"ass/internal/infrastructure/settings"

	"git.p.rtsl.onl/backend-platform/common/logger"
	"go.uber.org/fx"
)

var Module = fx.Module("infrastructure",
	codex.Module,
	fx.Provide(
		func() ports.SettingsRepository { return settings.Repository{} },
		config.Load,
		logger.New,
		fx.Annotate(
			logger.NewZapAdapter,
			fx.As(new(logger.Logger)),
		),
	),
)
