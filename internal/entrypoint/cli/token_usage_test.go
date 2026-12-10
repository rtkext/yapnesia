package cli

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestTokenUsageWiresLocalProviders(t *testing.T) {
	codexHome, kimiHome := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("KIMI_CODE_HOME", kimiHome)
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	t.Setenv("OPENCODE_DB", dbPath)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(codexHome, "sessions", "rollout-s.jsonl"),
		`{"type":"session_meta","payload":{"id":"codex","cwd":"/work/a","model":"gpt"}}`+"\n"+
			fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}`+"\n", now.Format(time.RFC3339)))
	write(filepath.Join(kimiHome, "session_index.jsonl"), `{"sessionId":"kimi","sessionDir":"sessions/workspace/kimi","workDir":"/work/b"}`+"\n")
	write(filepath.Join(kimiHome, "sessions/workspace/kimi/agents/main/wire.jsonl"),
		fmt.Sprintf(`{"type":"usage.record","time":%d,"agentId":"main","usageScope":"turn","model":"kimi","usage":{"output":20}}`+"\n", now.UnixMilli()))
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`
		CREATE TABLE session_v2(id TEXT PRIMARY KEY, directory TEXT, fork_session_id TEXT);
		CREATE TABLE session_message(id TEXT PRIMARY KEY, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, data TEXT);
		INSERT INTO session_v2 (id,directory) VALUES ('open','/work/c');
		INSERT INTO session_message VALUES ('msg_open','open','assistant',1,?,?);
	`, now.UnixMilli(), fmt.Sprintf(`{"model":{"providerID":"openrouter","id":"demo"},"time":{"completed":%d},"tokens":{"output":30}}`, now.UnixMilli())); err != nil {
		t.Fatal(err)
	}

	var stats usecases.TokenUsageUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&stats))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	rows, err := stats.Load(ctx, now.Add(-time.Hour), now)
	if err != nil || len(rows) != 3 ||
		rows[entity.TokenUsageKey{Agent: entity.SessionSourceCodex, Model: "gpt", Project: "/work/a"}].Total != 100 ||
		rows[entity.TokenUsageKey{Agent: entity.SessionSourceKimi, Model: "kimi", Project: "/work/b"}].Total != 20 ||
		rows[entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Model: "openrouter/demo", Project: "/work/c"}].Total != 30 {
		t.Fatalf("local providers not wired: %+v, %v", rows, err)
	}
}
