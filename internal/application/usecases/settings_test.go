package usecases_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

type settingsStore struct {
	table   entity.TableSettings
	loadErr error
	writes  int
}

func (s *settingsStore) Load(context.Context, entity.TableSettings) (entity.TableSettings, error) {
	return s.table, s.loadErr
}

func (s *settingsStore) Save(context.Context, entity.TableSettings) error { s.writes++; return nil }

func (s *settingsStore) LoadWidgetEnabled(_ context.Context, defaults bool) (bool, error) {
	return defaults, s.loadErr
}

func (s *settingsStore) SaveWidgetEnabled(context.Context, bool) error { s.writes++; return nil }

func TestSettingsLoadFallsBackToDefaultColumns(t *testing.T) {
	unreadable := errors.New("unreadable config")
	for _, tc := range []struct{ cause, wantErr error }{{fs.ErrNotExist, nil}, {unreadable, unreadable}} {
		service := usecases.NewSettingsUseCase(&settingsStore{loadErr: tc.cause})
		got, err := service.Load(t.Context())
		want := []string{"agent", "session", "date", "project", "msgs", "size"}
		if !errors.Is(err, tc.wantErr) || !slices.Equal(got.Columns, want) || got.DateMode != "timestamp" || got.DateFormat != "02-01-06 15:04" {
			t.Fatalf("Load with %v = %+v, %v; want default table settings and %v", tc.cause, got, err, tc.wantErr)
		}
	}
}

func TestSettingsRejectsInvalidColumnsBeforeWriting(t *testing.T) {
	store := &settingsStore{loadErr: fs.ErrNotExist}
	service := usecases.NewSettingsUseCase(store)
	for _, columns := range [][]string{{}, {"unknown"}, {"agent", "agent"}} {
		table := usecases.DefaultTableSettings()
		table.Columns = columns
		if err := service.Save(t.Context(), table); err == nil {
			t.Errorf("Save(%q) unexpectedly succeeded", columns)
		}
	}
	if store.writes != 0 {
		t.Fatalf("invalid settings caused %d writes", store.writes)
	}
}

func TestSettingsDoesNotReplaceInvalidOnDiskColumnsWithDefaults(t *testing.T) {
	table := usecases.DefaultTableSettings()
	table.Columns = []string{"future-column"}
	store := &settingsStore{table: table}
	service := usecases.NewSettingsUseCase(store)
	fallback, err := service.Load(t.Context())
	if err == nil {
		t.Fatal("existing unknown column should be rejected")
	}
	if err := service.Save(t.Context(), fallback); err == nil || store.writes != 0 {
		t.Fatalf("save should not replace an invalid existing config: %v, %d writes", err, store.writes)
	}
}

func TestSettingsRejectsInvalidTimeSettingsBeforeWriting(t *testing.T) {
	store := &settingsStore{loadErr: fs.ErrNotExist}
	service := usecases.NewSettingsUseCase(store)
	for _, tc := range []struct {
		mode   entity.DateMode
		format string
	}{
		{"", "02-01-06"}, {"unknown", "02-01-06"}, {"timestamp", ""}, {"relative", "\t"},
		{"timestamp", "02-01-06\n15:04"}, {"timestamp", "02-01-06\u202815:04"},
	} {
		table := usecases.DefaultTableSettings()
		table.DateMode, table.DateFormat = tc.mode, tc.format
		if err := service.Save(t.Context(), table); err == nil {
			t.Errorf("unexpectedly saved mode %q and layout %q", tc.mode, tc.format)
		}
	}
	if store.writes != 0 {
		t.Fatalf("invalid time settings caused %d writes", store.writes)
	}
}
