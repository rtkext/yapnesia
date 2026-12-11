package usecases

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"unicode"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type SettingsUseCase struct{ repository ports.SettingsRepository }

func NewSettingsUseCase(repository ports.SettingsRepository) SettingsUseCase {
	return SettingsUseCase{repository: repository}
}

func DefaultColumns() []string {
	return []string{"agent", "session", "date", "project", "msgs", "size"}
}

func DefaultTableSettings() entity.TableSettings {
	return entity.TableSettings{Columns: DefaultColumns(), DateMode: entity.DateTimestamp, DateFormat: "02-01-06 15:04"}
}

// Load supplies usable defaults even when it reports a configuration error.
func (u SettingsUseCase) Load(ctx context.Context) (entity.TableSettings, error) {
	defaults := DefaultTableSettings()
	table, err := u.repository.Load(ctx, defaults)
	if errors.Is(err, fs.ErrNotExist) {
		return defaults, nil
	}
	if err == nil {
		err = validateTable(table)
	}
	if err != nil {
		return defaults, err
	}
	return table, nil
}

func (u SettingsUseCase) Save(ctx context.Context, table entity.TableSettings) error {
	if err := validateTable(table); err != nil {
		return err
	}
	existing, err := u.Load(ctx)
	if err != nil {
		return fmt.Errorf("existing config: %w", err)
	}
	// Only :p changes the last selected preview visibility.
	table.PreviewVisible = existing.PreviewVisible
	return u.repository.Save(ctx, table)
}

func (u SettingsUseCase) SavePreviewVisibility(ctx context.Context, visible bool) error {
	table, err := u.Load(ctx)
	if err != nil || table.PreviewVisible == visible {
		return err
	}
	table.PreviewVisible = visible
	return u.repository.Save(ctx, table)
}

func (u SettingsUseCase) WidgetEnabled(ctx context.Context) (bool, error) {
	enabled, err := u.repository.LoadWidgetEnabled(ctx, true)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return enabled, err
}

func (u SettingsUseCase) SaveWidgetEnabled(ctx context.Context, enabled bool) error {
	return u.repository.SaveWidgetEnabled(ctx, enabled)
}

func validateTable(table entity.TableSettings) error {
	if err := validateColumns(table.Columns); err != nil {
		return err
	}
	if table.DateMode != entity.DateTimestamp && table.DateMode != entity.DateRelative {
		return fmt.Errorf("date_mode must be timestamp or relative, got %q", table.DateMode)
	}
	if strings.TrimSpace(table.DateFormat) == "" || strings.ContainsFunc(table.DateFormat, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) {
		return errors.New("date_format must be a nonempty single-line Go layout")
	}
	return nil
}

func validateColumns(columns []string) error {
	if len(columns) == 0 {
		return errors.New("select at least one column")
	}
	allowed := DefaultColumns()
	for i, column := range columns {
		if !slices.Contains(allowed, column) {
			return fmt.Errorf("unknown column %q", column)
		}
		if slices.Contains(columns[:i], column) {
			return fmt.Errorf("duplicate column %q", column)
		}
	}
	return nil
}
