package infrastructure

import (
	"ass/config"
	"git.p.rtsl.onl/backend-platform/common/logger"
	"go.uber.org/fx"
)

var Module = fx.Module("infrastructure",
	fx.Provide(
		config.Load,
		logger.New,
		fx.Annotate(
			logger.NewZapAdapter,
			fx.As(new(logger.Logger)),
		),
	),
)
