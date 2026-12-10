package opencode

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"
)

func TestOpenCodeDiscoveryDoesNotCreateMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("OPENCODE_DB", "beta.db")
	r := configuredSessions(providerconfig.NewRuntime(entity.ProviderStartupSettings{}))
	path := filepath.Join(dir, "opencode", "beta.db")
	if r.path != path {
		t.Fatalf("database path = %q, want %q", r.path, path)
	}
	if rows, err := r.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("missing db should have no sessions: %+v %v", rows, err)
	}
	if _, err := r.Get(t.Context(), "not-found"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("inspection without a database returned %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reader created a database: %v", err)
	}
}

func TestSessionReadsV2InlineAndSplitHistory(t *testing.T) {
	for _, split := range []bool{false, true} {
		name := "inline"
		if split {
			name = "split"
		}
		t.Run(name, func(t *testing.T) {
			db, path := fixture(t, split)
			r := NewSessionRepository(path)
			ctx := t.Context()
			rows, err := r.List(ctx)
			if err != nil || len(rows) != 2 || rows[0].Ref.ID != "child" ||
				rows[0].ParentRef.ID != "main" || rows[0].CWD != "/work/demo" || rows[1].Title != "Find the race" {
				t.Fatalf("catalog: %+v %v", rows, err)
			}
			session, err := r.Get(ctx, "main")
			if err != nil {
				t.Fatal(err)
			}
			var texts []string
			for _, e := range session.Entries {
				texts = append(texts, e.Text)
			}
			if !reflect.DeepEqual(texts, []string{"Find the race", "The worker is blocked", "{\"file\":\"worker.go\"}", "tool output", "Retry it"}) ||
				session.Entries[2].Kind != entity.SessionEntryToolCall || session.Entries[3].CallID != "tool-1" {
				t.Fatalf("entries: %+v", session.Entries)
			}
			hits, err := r.MatchTranscripts(ctx, []string{"main", "child"}, func(e entity.SessionEntry) bool {
				return strings.Contains(e.Text, "blocked") || strings.Contains(e.Text, "INJECTED")
			})
			if err != nil || !reflect.DeepEqual(hits, []string{"main"}) {
				t.Fatalf("search: %v %v", hits, err)
			}
			if next, err := r.Refresh(ctx, "main", session.Revision); err != nil || next != nil {
				t.Fatalf("unchanged: %+v %v", next, err)
			}
			if split {
				execute(t, db, "UPDATE session_part SET data=?,time_updated=time_updated+1 WHERE message_id='assistant' AND ordinal=0", `{"type":"text","text":"Updated part"}`)
			} else {
				execute(t, db, "UPDATE session_message SET data=?,time_updated=time_updated+1 WHERE id='assistant'", `{"content":[{"type":"text","text":"Updated part"}]}`)
			}
			if next, err := r.Refresh(ctx, "main", session.Revision); err != nil || next == nil || next.Entries[1].Text != "Updated part" {
				t.Fatalf("refresh: %+v %v", next, err)
			}
		})
	}
}

func TestRecentSessionUsageCountsCompletedRequestsWithoutCacheReads(t *testing.T) {
	_, path := fixture(t, false)
	r := NewSessionRepository(path)
	now := fixtureNow()
	rows, err := r.RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rates: %+v %v", rows, err)
	}
	for _, row := range rows {
		switch row.Session.Ref.ID {
		case "main":
			if row.TokensPerHour == nil || *row.TokensPerHour != 1800 {
				t.Fatalf("main rate: %+v", row)
			}
		case "child":
			if row.TokensPerHour != nil || row.ParentTitle != "Find the race" {
				t.Fatalf("child rate: %+v", row)
			}
		default:
			t.Fatalf("unexpected rate: %+v", row)
		}
	}
	if got := r.LastPromptAt(t.Context()); !got.Equal(now.Add(-2 * time.Minute)) {
		t.Fatalf("last prompt: %s", got)
	}
}

func TestV2ActivityAndRatesDoNotCountInjectedPromptsOrCopiedUsage(t *testing.T) {
	db, r := usageFixture(t)
	now := fixtureNow()
	execute(t, db, "INSERT INTO session_v2(id,directory,title,time_created,time_updated,fork_session_id) VALUES('fork','/work/fork','Fork',?,?,'deleted')", now.UnixMilli(), now.UnixMilli())
	copied := now.Add(-30 * time.Second).UnixMilli()
	execute(t, db, "INSERT INTO session_message VALUES('msg_forkevent_1','fork','user',1,?,?,?)",
		copied, copied, `{"text":"Copied from the source"}`)
	execute(t, db, "INSERT INTO session_message VALUES('msg_forkevent_2','fork','assistant',2,?,?,?)",
		copied, copied, fmt.Sprintf(`{"time":{"completed":%d},"tokens":{"output":900}}`, copied))
	execute(t, db, "INSERT INTO session_message VALUES('msg_context','main','user',10,?,?,?)",
		now.UnixMilli(), now.UnixMilli(), `{"text":"<system-reminder>Context-only</system-reminder>"}`)
	if got := r.LastPromptAt(t.Context()); !got.Equal(now.Add(-2 * time.Minute)) {
		t.Errorf("last real V2 prompt = %v", got)
	}
	rows, err := r.RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Session.Ref.ID == "fork" {
			if row.TokensPerHour != nil {
				t.Fatalf("fork inherited a measured rate: %v", *row.TokensPerHour)
			}
			return
		}
	}
	t.Fatal("fork should remain visible without a rate")
}

func fixtureNow() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) }

func BenchmarkOpenCodeCatalog(b *testing.B) {
	db, path := fixture(b, false)
	execute(b, db, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1000)
		INSERT INTO session_v2 (id,parent_id,directory,title,model,time_created,time_updated)
		SELECT 'bench-'||i,'','/work','Benchmark session',NULL,?,? FROM n`, fixtureNow().UnixMilli(), fixtureNow().UnixMilli())
	execute(b, db, `INSERT INTO session_message SELECT 'msg-'||id,id,'user',1,time_created,time_updated,'{"text":"Benchmark prompt"}'
		FROM session_v2 WHERE id LIKE 'bench-%'`)
	r := NewSessionRepository(path)
	b.ReportAllocs()
	for b.Loop() {
		if rows, err := r.List(b.Context()); err != nil || len(rows) != 1002 {
			b.Fatalf("catalog: %d rows, %v", len(rows), err)
		}
	}
}

func fixture(t testing.TB, split bool) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	execute(t, db, "PRAGMA journal_mode=WAL")
	execute(t, db, "CREATE TABLE session_v2(id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT, title TEXT, model TEXT, time_created INTEGER, time_updated INTEGER, fork_session_id TEXT)")
	execute(t, db, "CREATE TABLE session_message(id TEXT PRIMARY KEY, session_id TEXT, type TEXT, seq INTEGER, time_created INTEGER, time_updated INTEGER, data TEXT)")
	execute(t, db, "CREATE INDEX session_message_seq ON session_message(session_id,seq)")
	now := fixtureNow()
	for _, x := range []struct {
		id, parent, title string
		ago               time.Duration
	}{{"main", "", "", time.Minute}, {"child", "main", "Inspect worker", 30 * time.Second}, {"empty", "", "Untitled", time.Minute}} {
		execute(t, db, "INSERT INTO session_v2 (id,parent_id,directory,title,model,time_created,time_updated) VALUES(?,?,?,?,?,?,?)", x.id, x.parent, "/work/demo", x.title, `{"providerID":"openrouter","id":"demo-model"}`, now.Add(-3*time.Minute).UnixMilli(), now.Add(-x.ago).UnixMilli())
	}
	msg := func(id, session, kind string, seq int, payload string) {
		t.Helper()
		at := now.Add(-2 * time.Minute).UnixMilli()
		execute(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", id, session, kind, seq, at, at, payload)
	}
	msg("system", "main", "system", 1, `{"text":"INJECTED system"}`)
	msg("user", "main", "user", 2, `{"text":"<system-reminder>INJECTED prompt</system-reminder>Find the race"}`)
	msg("synthetic", "child", "synthetic", 1, `{"text":"INJECTED child"}`)
	msg("child-message", "child", "assistant", 2, `{"content":[{"type":"text","text":"Working"}]}`)
	payload := `"tokens":{"input":100,"output":20,"reasoning":5,"cache":{"read":900,"write":30}},"time":{"completed":` + strconv.FormatInt(now.Add(-time.Minute).UnixMilli(), 10) + "}}"
	body := `{"content":[{"type":"text","text":"The worker is blocked"},{"type":"reasoning","text":"INJECTED reasoning"},{"type":"tool","id":"tool-1","name":"read","state":{"input":{"file":"worker.go"},"status":"completed","content":[{"type":"text","text":"tool output"}]}}],`
	if split {
		execute(t, db, "CREATE TABLE session_part(message_id TEXT, session_id TEXT, ordinal INTEGER, type TEXT, call_id TEXT, time_created INTEGER, time_updated INTEGER, data TEXT)")
		execute(t, db, "INSERT INTO session_part VALUES(?,?,?,?,?,?,?,?)", "assistant", "main", 0, "text", nil, now.UnixMilli(), now.UnixMilli(), `{"text":"The worker is blocked"}`)
		execute(t, db, "INSERT INTO session_part VALUES(?,?,?,?,?,?,?,?)", "assistant", "main", 1, "tool", "tool-1", now.UnixMilli(), now.UnixMilli(), `{"name":"read","state":{"input":{"file":"worker.go"},"status":"completed","content":[{"type":"text","text":"tool output"}]}}`)
		body = "{"
	}
	msg("assistant", "main", "assistant", 3, body+payload)
	msg("next", "main", "user", 4, `{"text":"Retry it"}`)
	msg("empty-synthetic", "empty", "synthetic", 1, `{"text":"INJECTED"}`)
	return db, path
}

func execute(t testing.TB, db *sql.DB, stmt string, args ...any) {
	t.Helper()
	if _, err := db.Exec(stmt, args...); err != nil {
		t.Fatal(err)
	}
}
