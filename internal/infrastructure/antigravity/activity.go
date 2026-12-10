package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type quotaActivity struct {
	cliHome, desktopHome string
}

func (quotaActivity) Source() entity.SessionSource { return entity.SessionSourceAntigravity }

func (r quotaActivity) LastPromptAt(ctx context.Context) time.Time {
	latest := lastPromptAt(ctx, r.cliHome)
	if r.desktopHome != "" && r.desktopHome != r.cliHome {
		if desktop := lastPromptAt(ctx, r.desktopHome); desktop.After(latest) {
			latest = desktop
		}
	}
	if ctx.Err() != nil {
		return time.Time{}
	}
	return latest
}

func lastPromptAt(ctx context.Context, home string) time.Time {
	c, err := openStore(ctx, home)
	if err != nil || c == nil {
		return time.Time{}
	}
	defer c.close()
	rows, err := c.db.QueryContext(ctx, `SELECT CAST(last_user_input_time AS TEXT) FROM conversation_summaries
		WHERE typeof(last_user_input_step_index) = 'integer' AND last_user_input_step_index >= 0 AND last_user_input_time IS NOT NULL`)
	if err != nil {
		return time.Time{}
	}
	defer rows.Close()
	now := time.Now()
	var latest time.Time
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return time.Time{}
		}
		if at := parseCatalogTime(raw); !at.After(now) && at.After(latest) {
			latest = at
		}
	}
	if rows.Err() != nil || ctx.Err() != nil {
		return time.Time{}
	}
	return latest
}

func sharedQuotaSignIn(home string) bool {
	if home == "" || strings.TrimSpace(os.Getenv("GOOGLE_CLOUD_QUOTA_PROJECT")) != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGY_ADC_AUTH"))) {
	case "", "false", "0":
	default:
		return false
	}

	root, err := os.OpenRoot(filepath.Join(home, ".gemini"))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer root.Close()
	var cli struct {
		ModelProvider string `json:"modelProvider"`
	}
	var desktop struct {
		UserSettings struct {
			EnableADC bool `json:"enableAdc"`
		} `json:"userSettings"`
	}
	// Only check documented mode switches; the CLI remains responsible for sign-in.
	return readAuthMode(root, filepath.Join("antigravity-cli", "settings.json"), &cli) &&
		strings.TrimSpace(cli.ModelProvider) == "" &&
		readAuthMode(root, filepath.Join("config", "config.json"), &desktop) &&
		!desktop.UserSettings.EnableADC
}

func readAuthMode(root *os.Root, path string, out any) bool {
	file, _, err := sessionfiles.OpenRegular(root, path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	defer file.Close()
	const maxSettingsBytes = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(file, maxSettingsBytes+1))
	return err == nil && len(raw) <= maxSettingsBytes && json.Unmarshal(raw, out) == nil
}
