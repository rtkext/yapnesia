package openrouter

import (
	"os"
	"path/filepath"
	"strings"

	"yapnesia/config"
	"yapnesia/internal/application/ports"

	"go.uber.org/fx"
)

var Module = fx.Module("openrouter", fx.Provide(configureFunds))

type configuredFunds struct {
	fx.Out
	Funds    ports.OpenRouterFundsRepository
	Settings ports.OpenRouterKeySettings
}

func configureFunds() configuredFunds {
	settings := &keySettings{environment: strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		settings.path = filepath.Join(home, ".config", config.AppID, keyFilename)
	}
	key, status, _ := settings.resolve() // A broken override disables billing, not the browser.
	return configuredFunds{Funds: newFundsRepository(status.Kind, key), Settings: settings}
}
