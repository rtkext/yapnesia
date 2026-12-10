//go:build darwin && cgo

package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/menubar"

	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
)

func runDaemon(ctx context.Context, _ *cli.Command) (err error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	var quota quotaAdapters
	var funds ports.OpenRouterFundsRepository
	var activity usecases.SessionActivityUseCase
	var usage usecases.SessionUsageUseCase
	var brands agentBrands
	app := NewApp(fx.NopLogger, fx.Populate(&quota, &funds, &activity, &usage, &brands))
	if err := app.Err(); err != nil {
		return err
	}
	registered, err := quota.readers()
	if err != nil {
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
	providers := quota.daemonProviders(registered)
	viewBrands := make([]entity.AgentBrand, 0, len(providers))
	for _, provider := range providers {
		viewBrands = append(viewBrands, brands.forSource(provider.Source))
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	overview, sessions := make(chan struct{}, 1), make(chan struct{}, 1)
	frames := usecases.WatchDaemonUsage(ctx, usecases.DaemonUsageOptions{
		Providers: providers, LastPromptAt: activity.LastPromptAt, Sessions: usage.Execute,
		Funds: funds, RefreshOverview: overview, RefreshSessions: sessions,
	})
	err = menubar.Run(ctx, frames, overview, sessions, viewBrands)
	cancel()
	for range frames {
	}
	return err
}
