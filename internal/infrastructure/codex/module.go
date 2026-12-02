package codex

import (
	"ass/internal/application/ports"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/fx"
)

var Module = fx.Module("codex",
	fx.Provide(fx.Annotate(newConfiguredSessionRepository,
		fx.As(new(ports.SessionRepository)),
		fx.As(new(ports.SessionTranscriptRepository)),
		fx.ResultTags(`group:"session_repositories"`),
	)),
	fx.Provide(newConfiguredQuotaRepository),
)

func newConfiguredSessionRepository() (*SessionRepository, error) {
	home, err := configuredHome()
	if err != nil {
		return nil, err
	}
	return NewSessionRepository(home), nil
}

func newConfiguredQuotaRepository() (ports.QuotaRepository, error) {
	home, err := configuredHome()
	if err != nil {
		return nil, err
	}
	return NewQuotaRepository(home), nil
}

func configuredHome() (string, error) {
	home := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(userHome, ".codex")
	}
	return home, nil
}
