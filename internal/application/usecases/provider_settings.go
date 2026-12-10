package usecases

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"unicode"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type ProviderSettingsUseCase struct {
	repo      ports.ProviderSettingsRepository
	inspector ports.ProviderInspector
	startup   entity.ProviderStartupSettings
}

func NewProviderSettingsUseCase(repo ports.ProviderSettingsRepository, inspector ports.ProviderInspector, start entity.ProviderStartupSettings) *ProviderSettingsUseCase {
	start.Paths = maps.Clone(start.Paths)
	return &ProviderSettingsUseCase{repo: repo, inspector: inspector, startup: start}
}

func (u *ProviderSettingsUseCase) Startup() entity.ProviderStartupSettings {
	start := u.startup
	start.Paths = maps.Clone(start.Paths)
	return start
}

func (u *ProviderSettingsUseCase) Load(ctx context.Context) (entity.ProviderSettings, error) {
	return u.repo.LoadProviders(ctx)
}

func (u *ProviderSettingsUseCase) Save(ctx context.Context, source entity.SessionSource, paths entity.ProviderPaths) (entity.ProviderPaths, error) {
	if !source.HasProviderSettings() {
		return entity.ProviderPaths{}, fmt.Errorf("unknown provider %q", source)
	}

	var err error
	paths.Binary, err = cleanProviderPath("binary", paths.Binary)
	if err != nil {
		return entity.ProviderPaths{}, err
	}
	if source == entity.SessionSourceAntigravity && paths.Binary != "" {
		return entity.ProviderPaths{}, fmt.Errorf("Antigravity Desktop does not have a CLI binary")
	}
	paths.SessionsPath, err = cleanProviderPath("sessions_path", paths.SessionsPath)
	if err != nil {
		return entity.ProviderPaths{}, err
	}
	if err := u.repo.SaveProvider(ctx, source, paths); err != nil {
		return entity.ProviderPaths{}, err
	}
	return paths, nil
}

func (u *ProviderSettingsUseCase) Inspect(ctx context.Context, source entity.SessionSource, paths entity.ProviderPaths) entity.ProviderInstallation {
	return u.inspector.Inspect(ctx, source, paths)
}

func cleanProviderPath(name, path string) (string, error) {
	if strings.ContainsFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) {
		return "", fmt.Errorf("%s must be a single-line path without control characters", name)
	}
	path = strings.TrimSpace(path)
	if path != "" && !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") {
		return "", fmt.Errorf("%s must be absolute or start with ~/", name)
	}
	return path, nil
}
