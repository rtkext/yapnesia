package settings_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/settings"
)

func configPath(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return filepath.Join(home, ".config", "yapnesia", "config.toml")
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
		"unknown provider":      "[providers.other]\nbinary = \"/other\"\n",
		"unknown provider key":  "[providers.codex]\nversion = \"1.0\"\n",
		"invalid provider type": "[providers.codex]\nbinary = 42\n",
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
			if err := repo.SaveProvider(t.Context(), entity.SessionSourceCodex, entity.ProviderPaths{Binary: "/codex"}); err == nil {
				t.Fatal("SaveProvider should reject the existing document")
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

func TestRepositoryUsesTableDefaultsForProvidersOnlyDocument(t *testing.T) {
	path := configPath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[providers.codex]\nsessions_path = \"/manual/codex\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defaults := entity.TableSettings{Columns: []string{"agent"}, DateMode: entity.DateTimestamp, DateFormat: "15:04", PreviewVisible: true}
	got, err := (settings.Repository{}).Load(t.Context(), defaults)
	if err != nil || !slices.Equal(got.Columns, defaults.Columns) || got.DateMode != defaults.DateMode || got.DateFormat != defaults.DateFormat || !got.PreviewVisible {
		t.Fatalf("Load = %+v, %v; want %+v", got, err, defaults)
	}
}

func TestRepositoryPreservesNativeWidgetOptOutOnTableSave(t *testing.T) {
	path := configPath(t)
	repo := settings.Repository{}
	uc := usecases.NewSettingsUseCase(repo)
	if enabled, err := uc.WidgetEnabled(t.Context()); !enabled || err != nil {
		t.Fatalf("widget with no preference = %v, %v; want enabled", enabled, err)
	}
	if err := uc.SaveWidgetEnabled(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(t.Context(), entity.TableSettings{Columns: []string{"agent"}}); err != nil {
		t.Fatal(err)
	}
	if enabled, err := uc.WidgetEnabled(t.Context()); enabled || err != nil {
		t.Fatalf("widget after saving table = %v, %v; want disabled", enabled, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "[widget]") || !strings.Contains(string(data), "enabled = false") {
		t.Fatalf("table save lost widget opt-out: %q, %v", data, err)
	}
}

func TestRepositoryPreservesOtherSettingsOnProviderAndTableWrites(t *testing.T) {
	path := configPath(t)
	repo := settings.Repository{}
	ctx := t.Context()
	if got, err := repo.LoadProviders(ctx); err != nil || len(got) != 0 {
		t.Fatalf("LoadProviders without a config = %+v, %v", got, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := "[table]\ncolumns = [\"agent\"]\npreview_visible = true\n"
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	codex := entity.ProviderPaths{Binary: "/manual/codex/bin/codex", SessionsPath: "~/.codex-alt"}
	kimi := entity.ProviderPaths{SessionsPath: "/manual/kimi"}
	if err := repo.SaveProvider(ctx, entity.SessionSourceCodex, codex); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveProvider(ctx, entity.SessionSourceKimi, kimi); err != nil {
		t.Fatal(err)
	}
	defaults := entity.TableSettings{DateMode: entity.DateTimestamp, DateFormat: "15:04"}
	table, err := repo.Load(ctx, defaults)
	if err != nil || !slices.Equal(table.Columns, []string{"agent"}) || table.DateMode != defaults.DateMode || table.DateFormat != defaults.DateFormat || !table.PreviewVisible {
		t.Fatalf("provider save changed table settings: %+v, %v", table, err)
	}
	table.Columns = []string{"project", "session"}
	if err := repo.Save(ctx, table); err != nil {
		t.Fatal(err)
	}
	want := entity.ProviderSettings{entity.SessionSourceCodex: codex, entity.SessionSourceKimi: kimi}
	if got, err := repo.LoadProviders(ctx); err != nil || !maps.Equal(got, want) {
		t.Fatalf("provider settings after table save = %+v, %v; want %+v", got, err, want)
	}

	if err := repo.SaveProvider(ctx, entity.SessionSourceCodex, entity.ProviderPaths{}); err != nil {
		t.Fatal(err)
	}
	delete(want, entity.SessionSourceCodex)
	if got, err := repo.LoadProviders(ctx); err != nil || !maps.Equal(got, want) {
		t.Fatalf("provider settings after reset = %+v, %v; want %+v", got, err, want)
	}
}

func TestRepositoryKeepsConcurrentTableAndProviderUpdates(t *testing.T) {
	configPath(t)
	repo := settings.Repository{}
	ctx := t.Context()
	release := make(chan struct{})
	done := make(chan error, 3)
	table := entity.TableSettings{Columns: []string{"agent"}, PreviewVisible: true}
	go func() {
		<-release
		done <- repo.Save(ctx, table)
	}()
	want := entity.ProviderSettings{
		entity.SessionSourceCodex: {Binary: "/codex"},
		entity.SessionSourceKimi:  {Binary: "/kimi"},
	}
	for source, paths := range want {
		go func() {
			<-release
			done <- repo.SaveProvider(ctx, source, paths)
		}()
	}
	close(release)
	for range 3 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if got, err := repo.LoadProviders(ctx); err != nil || !maps.Equal(got, want) {
		t.Fatalf("concurrent saves lost provider settings: %+v, %v; want %+v", got, err, want)
	}
	if got, err := repo.Load(ctx, entity.TableSettings{}); err != nil || !slices.Equal(got.Columns, table.Columns) || !got.PreviewVisible {
		t.Fatalf("concurrent saves lost table settings: %+v, %v; want %+v", got, err, table)
	}
}
