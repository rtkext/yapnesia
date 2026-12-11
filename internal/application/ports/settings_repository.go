package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// SettingsRepository stores the session table and native widget configuration.
type SettingsRepository interface {
	// Load uses defaults for omitted optional keys and returns fs.ErrNotExist if the file is absent.
	Load(ctx context.Context, defaults entity.TableSettings) (entity.TableSettings, error)
	Save(context.Context, entity.TableSettings) error
	LoadWidgetEnabled(ctx context.Context, defaultValue bool) (bool, error)
	SaveWidgetEnabled(context.Context, bool) error
}
