package cli

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/fx"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

func TestSessionUsageWiringReadsEveryProviderOffline(t *testing.T) {
	codexHome, kimiHome := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("KIMI_CODE_HOME", kimiHome)
	dbPath := filepath.Join(t.TempDir(), "opencode.db")
	t.Setenv("OPENCODE_DB", dbPath)
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Add(-time.Minute)
	codexCounter := func(at time.Time, total int) string {
		return fmt.Sprintf("{\"timestamp\":%q,\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"total_token_usage\":{\"total_tokens\":%d}}}}\n", at.Format(time.RFC3339Nano), total)
	}
	write(filepath.Join(codexHome, "sessions", "rollout-synthetic.jsonl"),
		"{\"type\":\"session_meta\",\"payload\":{\"id\":\"cc\"}}\n"+codexCounter(now.Add(-time.Minute), 100)+codexCounter(now, 300))
	kimiDir := filepath.Join(kimiHome, "sessions", "workspace", "kk")
	write(filepath.Join(kimiHome, "session_index.jsonl"), fmt.Sprintf("{\"sessionId\":\"kk\",\"sessionDir\":%q}\n", kimiDir))
	write(filepath.Join(kimiDir, "agents", "main", "wire.jsonl"),
		fmt.Sprintf("{\"type\":\"usage.record\",\"time\":%d,\"agentId\":\"main\",\"usageScope\":\"turn\",\"usage\":{\"output\":100}}\n", now.UnixMilli()))

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE session_v2(id TEXT, parent_id TEXT, directory TEXT, title TEXT, model TEXT, time_created INTEGER, time_updated INTEGER, fork_session_id TEXT)")
	exec("CREATE TABLE session_message(id TEXT, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, time_updated INTEGER, data TEXT)")
	exec("INSERT INTO session_v2 VALUES('oo',NULL,'/work/oc','OpenCode fixture',NULL,?,?,NULL)", now.UnixMilli(), now.UnixMilli())
	exec("INSERT INTO session_message VALUES('msg','oo','assistant',1,?,?,?)", now.UnixMilli(), now.UnixMilli(),
		fmt.Sprintf("{\"tokens\":{\"output\":50},\"time\":{\"completed\":%d}}", now.UnixMilli()))

	var usage usecases.SessionUsageUseCase
	var getter usecases.SessionGetterUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&usage, &getter))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	rows, err := usage.Execute(t.Context())
	want := map[entity.SessionSource]float64{entity.SessionSourceCodex: 2400, entity.SessionSourceKimi: 1200, entity.SessionSourceOpenCode: 600}
	if err != nil || len(rows) != len(want) {
		t.Fatalf("expected all providers' local rates, got %d rows: %v", len(rows), err)
	}
	for _, row := range rows {
		source := row.Session.Ref.Source
		if rate, ok := want[source]; !ok || row.TokensPerHour == nil || *row.TokensPerHour != rate {
			t.Fatalf("unexpected rate for %s: %+v", source, row)
		}
		delete(want, source)
	}
	if sessions, err := getter.Execute(t.Context(), entity.SessionSourceOpenCode); err != nil || len(sessions) != 1 || sessions[0].Ref.ID != "oo" {
		t.Fatalf("OpenCode was not registered in the session catalog: %+v %v", sessions, err)
	}
}
