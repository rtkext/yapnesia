package settings

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"ass/internal/domain/entity"

	"github.com/BurntSushi/toml"
)

type Repository struct{}

type document struct {
	Table tableDocument `toml:"table"`
}

type tableDocument struct {
	Columns    []string        `toml:"columns"`
	DateMode   entity.DateMode `toml:"date_mode"`
	DateFormat string          `toml:"date_format"`
}

func (Repository) Load(ctx context.Context, defaults entity.TableSettings) (entity.TableSettings, error) {
	if err := ctx.Err(); err != nil {
		return entity.TableSettings{}, err
	}
	path, err := configPath()
	if err != nil {
		return entity.TableSettings{}, err
	}
	return readTable(path, defaults)
}

func (Repository) Save(ctx context.Context, table entity.TableSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	if _, err := readTable(path, entity.TableSettings{}); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	data := document{Table: tableDocument(table)}
	err = toml.NewEncoder(file).Encode(data)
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
	return filepath.Join(home, ".config", "ass", "config.toml"), nil
}

func readTable(path string, defaults entity.TableSettings) (entity.TableSettings, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return entity.TableSettings{}, err
	}
	if !info.Mode().IsRegular() {
		return entity.TableSettings{}, fmt.Errorf("%s is not a regular file", path)
	}
	data := document{Table: tableDocument{DateMode: defaults.DateMode, DateFormat: defaults.DateFormat}}
	meta, err := toml.DecodeFile(path, &data)
	if err != nil {
		return entity.TableSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	if rest := meta.Undecoded(); len(rest) != 0 {
		return entity.TableSettings{}, fmt.Errorf("unsupported config key %s in %s", rest[0], path)
	}
	if !meta.IsDefined("table", "columns") {
		return entity.TableSettings{}, fmt.Errorf("missing table.columns in %s", path)
	}
	return entity.TableSettings(data.Table), nil
}
