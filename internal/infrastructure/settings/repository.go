package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"yapnesia/config"
	"yapnesia/internal/domain/entity"

	"github.com/BurntSushi/toml"
)

type Repository struct{}

var writeMu sync.Mutex

type document struct {
	Table     *tableDocument                  `toml:"table"`
	Providers map[string]entity.ProviderPaths `toml:"providers,omitempty"`
	Widget    *widgetDocument                 `toml:"widget,omitempty"`
}

type widgetDocument struct {
	Enabled *bool `toml:"enabled"`
}

type tableDocument struct {
	Columns        []string         `toml:"columns"`
	DateMode       *entity.DateMode `toml:"date_mode"`
	DateFormat     *string          `toml:"date_format"`
	QuotaWidget    *bool            `toml:"quota_widget"`
	PreviewVisible *bool            `toml:"preview_visible"`
}

func (Repository) Load(ctx context.Context, defaults entity.TableSettings) (entity.TableSettings, error) {
	doc, err := loadDocument(ctx)
	if err != nil {
		return entity.TableSettings{}, err
	}
	if table := doc.Table; table != nil {
		defaults.Columns = table.Columns
		if table.DateMode != nil {
			defaults.DateMode = *table.DateMode
		}
		if table.DateFormat != nil {
			defaults.DateFormat = *table.DateFormat
		}
		if table.QuotaWidget != nil {
			defaults.QuotaWidget = *table.QuotaWidget
		}
		if table.PreviewVisible != nil {
			defaults.PreviewVisible = *table.PreviewVisible
		}
	}
	return defaults, nil
}

func (Repository) Save(ctx context.Context, table entity.TableSettings) error {
	return updateDocument(ctx, func(doc *document) bool {
		doc.Table = &tableDocument{
			Columns:        table.Columns,
			DateMode:       &table.DateMode,
			DateFormat:     &table.DateFormat,
			QuotaWidget:    &table.QuotaWidget,
			PreviewVisible: &table.PreviewVisible,
		}
		return true
	})
}

func (Repository) LoadWidgetEnabled(ctx context.Context, defaultValue bool) (bool, error) {
	doc, err := loadDocument(ctx)
	if err != nil {
		return false, err
	}
	if doc.Widget == nil || doc.Widget.Enabled == nil {
		return defaultValue, nil
	}
	return *doc.Widget.Enabled, nil
}

func (Repository) SaveWidgetEnabled(ctx context.Context, enabled bool) error {
	return updateDocument(ctx, func(doc *document) bool {
		doc.Widget = &widgetDocument{Enabled: &enabled}
		return true
	})
}

func (Repository) LoadProviders(ctx context.Context) (entity.ProviderSettings, error) {
	doc, err := loadDocument(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result := make(entity.ProviderSettings, len(doc.Providers))
	for key, paths := range doc.Providers {
		result[entity.SessionSource(key)] = paths
	}
	return result, nil
}

func (Repository) SaveProvider(ctx context.Context, source entity.SessionSource, paths entity.ProviderPaths) error {
	if !source.HasProviderSettings() {
		return fmt.Errorf("unknown provider %q", source)
	}
	key := string(source)
	return updateDocument(ctx, func(doc *document) bool {
		if paths == (entity.ProviderPaths{}) {
			_, exists := doc.Providers[key]
			delete(doc.Providers, key)
			return exists
		}
		if doc.Providers == nil {
			doc.Providers = make(map[string]entity.ProviderPaths)
		}
		doc.Providers[key] = paths
		return true
	})
}

func updateDocument(ctx context.Context, update func(*document) bool) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	unlock, err := lockConfigWrite(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := readDocument(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !update(&doc) {
		return nil
	}
	return writeDocument(ctx, path, doc)
}

func writeDocument(ctx context.Context, path string, doc document) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = toml.NewEncoder(file).Encode(doc)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", config.AppID, "config.toml"), nil
}

func loadDocument(ctx context.Context) (document, error) {
	if err := ctx.Err(); err != nil {
		return document{}, err
	}
	path, err := configPath()
	if err != nil {
		return document{}, err
	}
	return readDocument(path)
}

func readDocument(path string) (document, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return document{}, err
	}
	if !info.Mode().IsRegular() {
		return document{}, fmt.Errorf("%s is not a regular file", path)
	}
	var data document
	meta, err := toml.DecodeFile(path, &data)
	if err != nil {
		return document{}, fmt.Errorf("%s: %w", path, err)
	}
	if rest := meta.Undecoded(); len(rest) != 0 {
		return document{}, fmt.Errorf("unsupported config key %s in %s", rest[0], path)
	}
	if data.Table != nil && !meta.IsDefined("table", "columns") {
		return document{}, fmt.Errorf("missing table.columns in %s", path)
	}
	for source := range data.Providers {
		if !entity.SessionSource(source).HasProviderSettings() {
			return document{}, fmt.Errorf("unknown provider %q in %s", source, path)
		}
	}
	return data, nil
}
