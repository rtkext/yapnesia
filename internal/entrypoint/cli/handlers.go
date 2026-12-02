package cli

import (
	"context"
	"errors"

	"ass/internal/application/usecases"
	"ass/internal/entrypoint/tui"

	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
)

// RunCommand defines the 'run' command for running the application
func RunCommand() *cli.Command {
	return &cli.Command{
		Name:    "run",
		Aliases: []string{"r", "start"},
		Usage:   "Run the application",
		Action: func(ctx context.Context, _ *cli.Command) error {
			return runTUI(ctx)
		},
	}
}

func runTUI(ctx context.Context) (err error) {
	var getter usecases.SessionGetterUseCase
	var inspector usecases.SessionInspectorUseCase
	var settings usecases.SettingsUseCase
	var search usecases.SessionSearchUseCase
	var quota usecases.QuotaGetterUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&getter, &inspector, &settings, &search, &quota))
	if err := app.Err(); err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), app.StopTimeout())
		defer cancel()
		err = errors.Join(err, app.Stop(stopCtx))
	}()
	return tui.Run(ctx, getter, inspector, settings, search, quota)
}
