package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.uber.org/fx"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

func TestKimiHistoryAndQuotaWiringWithoutCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("KIMI_CODE_HOME", home)
	t.Setenv("KIMI_CODE_API_KEY", "")
	t.Setenv("KIMI_CODE_BASE_URL", "")
	if err := os.MkdirAll(filepath.Join(home, "user-history"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "user-history", "test.jsonl"), []byte("synthetic prompt"), 0600); err != nil {
		t.Fatal(err)
	}
	var adapters quotaAdapters
	var getter usecases.SessionGetterUseCase
	var activity usecases.SessionActivityUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&adapters, &getter, &activity))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	readers, err := adapters.readers()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(readers, func(provider ports.QuotaProvider) bool { return provider.Source == entity.SessionSourceKimi })
	if index < 0 {
		t.Fatal("missing Kimi quota provider")
	}
	ctx := t.Context()
	if rows, err := getter.Execute(ctx, entity.SessionSourceKimi); err != nil || len(rows) != 0 {
		t.Fatalf("Kimi catalog without login: %d rows, %v", len(rows), err)
	}
	if !activity.Active(ctx, entity.SessionSourceKimi) || activity.Active(ctx, entity.SessionSourceCodex) {
		t.Fatal("wrong provider activity from prompt-history metadata")
	}
	if _, err := readers[index].Reader.Read(ctx); err == nil {
		t.Fatal("expected Kimi to report missing authorization without credentials")
	}
}
