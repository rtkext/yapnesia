package ports

import (
	"context"

	"yapnesia/internal/domain/entity"
)

// SettingsRepository stores the session table configuration.
type SettingsRepository interface {
	// Load uses defaults for omitted optional keys and returns fs.ErrNotExist if the file is absent.
	Load(ctx context.Context, defaults entity.TableSettings) (entity.TableSettings, error)
	Save(context.Context, entity.TableSettings) error
}
