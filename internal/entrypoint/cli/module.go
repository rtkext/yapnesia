package cli

import (
	"ass/internal/application"
	"ass/internal/entrypoint"
	"ass/internal/infrastructure"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
)

// baseModules returns common modules for all app types
func baseModules() fx.Option {
	return fx.Options(
		infrastructure.Module,
		application.Module,
		fx.WithLogger(func(logger *zap.Logger) fxevent.Logger {
			return &fxevent.ZapLogger{Logger: logger}
		}),
	)
}

// NewApp creates a full FX application
func NewApp(options ...fx.Option) *fx.App {
	return fx.New(
		baseModules(),
		entrypoint.Module,
		fx.Options(options...),
	)
}
