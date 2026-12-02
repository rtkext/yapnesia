package application_test

import (
	"ass/internal/application"
	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
	"ass/internal/infrastructure"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/fx"
)

func TestCodexHistoryFxComposition(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	sessions := filepath.Join(home, "sessions")
	if err := os.Mkdir(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	log := `{"type":"session_meta","payload":{"id":"fx-session","cwd":"/work"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"wired"}]}}
`
	if err := os.WriteFile(filepath.Join(sessions, "rollout-fx.jsonl"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}

	var getter usecases.SessionGetterUseCase
	var inspector usecases.SessionInspectorUseCase
	var quota usecases.QuotaGetterUseCase
	app := fx.New(fx.NopLogger, application.Module, infrastructure.Module, fx.Populate(&getter, &inspector, &quota))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}

	rows, err := getter.Execute(t.Context(), entity.SessionSourceCodex)
	if err != nil || len(rows) != 1 || rows[0].Ref.ID != "fx-session" {
		t.Fatalf("list through Fx = %+v, %v", rows, err)
	}
	got, err := inspector.Execute(t.Context(), rows[0].Ref)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Text != "wired" {
		t.Fatalf("inspect through Fx = %+v, %v", got, err)
	}
}
