package cli

import (
	"ass/internal/entrypoint"
	"ass/internal/infrastructure"
	"ass/internal/usecase"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
)

// baseModules returns common modules for all app types
func baseModules() fx.Option {
	return fx.Options(
		infrastructure.Module,
		usecase.Module,
		fx.WithLogger(func(logger *zap.Logger) fxevent.Logger {
			return &fxevent.ZapLogger{Logger: logger}
		}),
	)
}

// NewApp creates a full FX application
func NewApp() *fx.App {
	return fx.New(
		baseModules(),
		entrypoint.Module,
	)
}
