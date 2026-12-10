package infrastructure

import (
	"ass/config"
	"ass/internal/application/ports"
	"ass/internal/domain/entity"
	"ass/internal/infrastructure/antigravity"
	"ass/internal/infrastructure/codex"
	"ass/internal/infrastructure/kimi"
	"ass/internal/infrastructure/linkhost"
	"ass/internal/infrastructure/opencode"
	"ass/internal/infrastructure/openrouter"
	"ass/internal/infrastructure/providerconfig"
	"ass/internal/infrastructure/sessionindex"
	"ass/internal/infrastructure/settings"
	"context"
	"os"
	"path/filepath"

	"go.uber.org/fx"
)

var Module = fx.Module("infrastructure",
	codex.Module,
	kimi.Module,
	opencode.Module,
	antigravity.Module,
	openrouter.Module,
	fx.Provide(
		func() ports.SettingsRepository { return settings.Repository{} },
		func() ports.ProviderSettingsRepository { return settings.Repository{} },
		func() ports.ProviderInspector { return providerconfig.Resolver{} },
		newProviderStartup,
		providerconfig.NewRuntime,
		func() ports.PreviewLinkHost { return linkhost.Host{} },
		newSessionIndex,
		config.Load,
		newLogger,
	),
)

func newProviderStartup(repo ports.ProviderSettingsRepository) entity.ProviderStartupSettings {
	paths, err := repo.LoadProviders(context.Background())
	return entity.ProviderStartupSettings{Paths: paths, Err: err}
}

func newSessionIndex(lifecycle fx.Lifecycle) ports.SessionIndexStore {
	var path string
	if cache, err := os.UserCacheDir(); err == nil && filepath.IsAbs(cache) {
		path = filepath.Join(cache, "ass", "session-index", "index.sqlite")
	}
	index := sessionindex.New(path)
	lifecycle.Append(fx.Hook{
		OnStop: func(context.Context) error { return index.Close() },
	})
	return index
}
