package infrastructure

import (
	"context"
	"os"
	"path/filepath"
	"yapnesia/config"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/antigravity"
	"yapnesia/internal/infrastructure/codex"
	"yapnesia/internal/infrastructure/kimi"
	"yapnesia/internal/infrastructure/linkhost"
	"yapnesia/internal/infrastructure/opencode"
	"yapnesia/internal/infrastructure/openrouter"
	"yapnesia/internal/infrastructure/providerconfig"
	"yapnesia/internal/infrastructure/sessionindex"
	"yapnesia/internal/infrastructure/settings"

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
		path = filepath.Join(cache, config.AppID, "session-index", "index.sqlite")
	}
	index := sessionindex.New(path)
	lifecycle.Append(fx.Hook{
		OnStop: func(context.Context) error { return index.Close() },
	})
	return index
}
