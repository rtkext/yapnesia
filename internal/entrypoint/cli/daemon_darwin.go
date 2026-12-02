//go:build darwin && cgo

package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"ass/internal/application/usecases"
	"ass/internal/entrypoint/menubar"

	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
)

func runDaemon(ctx context.Context, _ *cli.Command) (err error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var quota usecases.QuotaGetterUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&quota))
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
	return menubar.Run(ctx, menubar.Provider{Name: "C", Reader: quota})
}
