package settings_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ass/internal/domain/entity"
	"ass/internal/infrastructure/settings"
)

func configPath(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return filepath.Join(home, ".config", "ass", "config.toml")
}

func TestRepositoryStoresTableSettingsAtHomeConfigPath(t *testing.T) {
	path := configPath(t)
	repo := settings.Repository{}
	if _, err := repo.Load(t.Context(), entity.TableSettings{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load without a file: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load created config or failed to check it: %v", err)
	}
	want := entity.TableSettings{Columns: []string{"project", "agent"}, DateMode: "relative", DateFormat: "2006/01/02 15:04:05"}
	if err := repo.Save(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "[table]") || !strings.Contains(string(data), `columns = ["project", "agent"]`) ||
		!strings.Contains(string(data), `date_mode = "relative"`) || !strings.Contains(string(data), `date_format = "2006/01/02 15:04:05"`) {
		t.Fatalf("config = %q, %v", data, err)
	}
	got, err := repo.Load(t.Context(), entity.TableSettings{})
	if err != nil || !slices.Equal(got.Columns, want.Columns) || got.DateMode != want.DateMode || got.DateFormat != want.DateFormat {
		t.Fatalf("Load = %+v, %v; want %+v", got, err, want)
	}
}

func TestRepositoryDoesNotOverwriteAnUnreadableConfig(t *testing.T) {
	for name, original := range map[string]string{
		"broken TOML":           "[table\ncolumns = [",
		"unsupported settings":  "[table]\ncolumns = [\"size\"]\n[preview]\nvisible = false\n",
		"missing columns array": "[table]\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := configPath(t)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			repo := settings.Repository{}
			if err := repo.Save(t.Context(), entity.TableSettings{Columns: []string{"date"}, DateMode: "relative", DateFormat: "02-01-06"}); err == nil {
				t.Fatal("Save should reject the existing document")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != original {
				t.Fatalf("existing config changed: %q, %v", got, err)
			}
		})
	}
}

func TestRepositoryDefaultsOnlyMissingDateSettingsInLegacyConfig(t *testing.T) {
	path := configPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	repo := settings.Repository{}
	defaults := entity.TableSettings{DateMode: "timestamp", DateFormat: "02-01-06 15:04"}
	for _, tc := range []struct{ extra, wantFormat string }{{"", defaults.DateFormat}, {"date_format = \"\"\n", ""}} {
		if err := os.WriteFile(path, []byte("[table]\ncolumns = [\"date\", \"session\"]\n"+tc.extra), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Load(t.Context(), defaults)
		if err != nil || got.DateMode != defaults.DateMode || got.DateFormat != tc.wantFormat || !slices.Equal(got.Columns, []string{"date", "session"}) {
			t.Fatalf("Load = %+v, %v; want legacy columns, default mode and layout %q", got, err, tc.wantFormat)
		}
	}
}
