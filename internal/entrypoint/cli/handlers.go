package cli

import (
	"context"
	"errors"
	"fmt"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/tui"

	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
)

// RunCommand defines the 'run' command for running the application
func RunCommand() *cli.Command {
	return &cli.Command{
		Name:    "run",
		Aliases: []string{"r", "start"},
		Usage:   "Browse local sessions (default)",
		Action:  RunTUI,
	}
}

func RunTUI(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return fmt.Errorf("unexpected argument %q; see yapnesia --help", cmd.Args().First())
	}
	launch, err := browseSessions(ctx)
	if err != nil || launch == nil {
		return err
	}
	return launch()
}

func browseSessions(ctx context.Context) (launch func() error, err error) {
	var getter usecases.SessionGetterUseCase
	var inspector usecases.SessionInspectorUseCase
	var settings usecases.SettingsUseCase
	var search usecases.SessionSearchUseCase
	var quota quotaAdapters
	var funds ports.OpenRouterFundsRepository
	var openRouterKeys ports.OpenRouterKeySettings
	var links usecases.PreviewLinkUseCase
	var activity usecases.SessionActivityUseCase
	var brands agentBrands
	var history historyAdapters
	var stats usecases.TokenUsageUseCase
	var resume usecases.ResumeUseCase
	var deletion usecases.DeleteSessionUseCase
	var index *usecases.SessionIndexUseCase
	var providerSettings *usecases.ProviderSettingsUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&getter, &inspector, &settings, &search, &quota, &funds, &openRouterKeys, &links, &activity, &brands, &history, &stats, &resume, &deletion, &index, &providerSettings))
	if err := app.Err(); err != nil {
		return nil, err
	}
	quotaProviders, err := quota.readers()
	if err != nil {
		return nil, err
	}
	if err := app.Start(ctx); err != nil {
		return nil, err
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), app.StopTimeout())
		defer cancel()
		err = errors.Join(err, app.Stop(stopCtx))
	}()
	return tui.Run(ctx, tui.RunOptions{
		Getter: getter, Inspector: inspector, Settings: settings, Search: search,
		QuotaProviders:  quotaProviders,
		OpenRouterFunds: funds, OpenRouterKeys: openRouterKeys, Links: links, Activity: activity, Brands: brands.Brands,
		SessionSources: catalogSources(history.Repositories), Stats: stats, Resume: resume,
		Deletion: deletion, Index: index, ProviderSettings: providerSettings,
		PrepareResume:    func(command entity.ResumeCommand) (func() error, error) { return prepareResume(ctx, command) },
		SyncNativeWidget: nativeWidgetSync(settings),
	})
}
