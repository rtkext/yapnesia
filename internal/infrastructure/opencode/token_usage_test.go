package opencode

import (
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

func TestReadTokenUsageAttributesStepsAndCompactions(t *testing.T) {
	db, r := usageFixture(t)
	until := fixtureNow()
	since := until.Add(-40 * time.Second)
	insert := func(id, session, kind, model, tokens string, created time.Time, completed string) {
		t.Helper()
		execute(t, db, "INSERT INTO session_message VALUES(?,?,?,?,?,?,?)", id, session, kind, 10,
			created.UnixMilli(), until.UnixMilli(), fmt.Sprintf(
				`{"model":{"providerID":"openrouter","id":%q},"time":{"completed":%s},"tokens":%s}`, model, completed, tokens))
	}
	stamp := func(at time.Time) string { return fmt.Sprint(at.UnixMilli()) }
	insert("settled", "main", "assistant", "steps", `{"input":100,"output":20,"reasoning":5,"cache":{"read":900,"write":30}}`,
		since.Add(-time.Minute), stamp(since))
	insert("subagent", "child", "assistant", "steps", `{"input":10,"output":5}`, since, stamp(until))
	insert("compact", "main", "compaction", "summary", `{"input":20,"output":10,"reasoning":2,"cache":{"read":80,"write":0}}`, since, "null")
	insert("old-assistant", "main", "assistant", "steps", `{"output":99}`, since.Add(-time.Second), stamp(since.Add(-time.Second)))
	insert("old-compaction", "main", "compaction", "summary", `{"output":99}`, since.Add(-time.Second), "null")
	insert("future", "main", "assistant", "steps", `{"output":99}`, until, stamp(until.Add(time.Second)))
	insert("pending", "main", "assistant", "steps", `{"output":99}`, since, "null")

	got, err := r.ReadTokenUsage(t.Context(), since, until)
	want := entity.TokenUsageTotals{
		{Agent: entity.SessionSourceOpenCode, Model: "openrouter/steps", Project: "/work/demo"}:   {Total: 1070, CacheableInput: 1030, CachedInput: 900},
		{Agent: entity.SessionSourceOpenCode, Model: "openrouter/summary", Project: "/work/demo"}: {Total: 112, CacheableInput: 100, CachedInput: 80},
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("usage by step model and project = %+v, %v; want %+v", got, err, want)
	}
}

func TestReadTokenUsageSkipsCopiedForkHistoryWithoutItsSource(t *testing.T) {
	db, r := usageFixture(t)
	now := fixtureNow()
	execute(t, db, "INSERT INTO session_v2(id,directory,fork_session_id) VALUES('fork','/work/fork','removed')")
	for _, row := range []struct {
		id  string
		seq int
		out int
	}{{"msg_02ac45df8002abcdefghijkLmn_3", 3, 300}, {"msg_02ac45df8002abcdefghijkLmo", 4, 17}} {
		execute(t, db, "INSERT INTO session_message VALUES(?,'fork','assistant',?,?,?,?)", row.id, row.seq, now.UnixMilli(), now.UnixMilli(),
			fmt.Sprintf(`{"time":{"completed":%d},"tokens":{"output":%d}}`, now.UnixMilli(), row.out))
	}
	got, err := r.ReadTokenUsage(t.Context(), time.Time{}, now)
	key := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: "/work/fork"}
	if err != nil || got[key].Total != 17 {
		t.Fatalf("fork should contribute only its new work: %+v, %v", got, err)
	}
}

func TestReadTokenUsageReturnsPartialTotalsForInvalidCounters(t *testing.T) {
	db, r := usageFixture(t)
	now := fixtureNow()
	execute(t, db, "INSERT INTO session_message VALUES('msg_bad','main','assistant',10,?,?,?)", now.UnixMilli(), now.UnixMilli(),
		fmt.Sprintf(`{"time":{"completed":%d},"tokens":{"input":-1,"output":40}}`, now.UnixMilli()))
	got, err := r.ReadTokenUsage(t.Context(), time.Time{}, now)
	key := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: "/work/demo"}
	if err == nil || got[key].Total != 1055 {
		t.Fatalf("invalid counters should not erase or change valid totals: %+v, %v", got, err)
	}
}

func TestReadV1TokenUsagePrefersStepsOverMessageCounters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	until := fixtureNow()
	since := until.Add(-time.Hour)
	addV1Schema(t, db, since.Add(-time.Hour))
	// Late V1 can have this table without using the V2 session schema.
	execute(t, db, "CREATE TABLE session_message(id TEXT PRIMARY KEY)")
	execute(t, db, "INSERT INTO session VALUES('fork','/work/copied',?)", since.UnixMilli())
	insert := func(id, session, model string, created, completed time.Time, tokens string) {
		t.Helper()
		execute(t, db, "INSERT INTO message VALUES(?,?,?,?)", id, session, created.UnixMilli(),
			fmt.Sprintf(`{"role":"assistant","providerID":"openrouter","modelID":%q,"time":{"completed":%d},"tokens":%s}`, model, completed.UnixMilli(), tokens))
	}
	step := func(id, message, session string, at time.Time, tokens string) {
		t.Helper()
		execute(t, db, "INSERT INTO part VALUES(?,?,?,?,?)", id, message, session, at.UnixMilli(),
			fmt.Sprintf(`{"type":"step-finish","tokens":%s}`, tokens))
	}

	finish := since.Add(30 * time.Minute)
	lastStep := `{"input":5,"output":10,"reasoning":2,"cache":{"read":15,"write":0},"total":30}`
	insert("steps", "main", "large", since.Add(-time.Minute), finish, lastStep)
	step("older", "steps", "main", since.Add(-time.Second), `{"output":99}`)
	step("first", "steps", "main", since, `{"input":10,"output":20,"reasoning":3,"cache":{"read":40,"write":5},"total":75}`)
	step("last", "steps", "main", finish, lastStep)
	insert("only-old-part", "main", "large", since.Add(-time.Minute), finish, `{"output":99}`)
	step("outside", "only-old-part", "main", since.Add(-time.Second), `{"output":99}`)
	insert("old-data", "main", "large", since, finish, `{"output":7}`)
	step("migrated", "old-data", "main", until.Add(time.Hour), `{"output":7}`)
	insert("no-parts", "main", "small", since, until, `{"input":5,"output":4,"reasoning":3}`)
	insert("bad-total", "main", "small", since, until, `{"input":10,"output":2,"cache":{"read":10,"write":5},"total":12}`)
	insert("copy", "fork", "large", since.Add(-time.Minute), finish, `{"output":1000}`)
	step("copied-part", "copy", "fork", since, `{"output":1000}`)
	insert("new-fork-work", "fork", "large", since, until, `{"output":8}`)

	got, err := NewSessionRepository(path).ReadTokenUsage(t.Context(), since, until)
	want := entity.TokenUsageTotals{
		{Agent: entity.SessionSourceOpenCode, Model: "openrouter/large", Project: "/work/demo"}:   {Total: 112, CacheableInput: 75, CachedInput: 55},
		{Agent: entity.SessionSourceOpenCode, Model: "openrouter/small", Project: "/work/demo"}:   {Total: 39, CacheableInput: 25, CachedInput: 10},
		{Agent: entity.SessionSourceOpenCode, Model: "openrouter/large", Project: "/work/copied"}: {Total: 8},
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("V1 usage = %+v, %v; want %+v", got, err, want)
	}
}

func TestReadTokenUsagePrefersV2WhenDatabaseAlsoHasV1Tables(t *testing.T) {
	db, r := usageFixture(t)
	now := fixtureNow()
	addV1Schema(t, db, now.Add(-time.Hour))
	execute(t, db, "INSERT INTO message VALUES('v1-copy','main',?,?)", now.UnixMilli(),
		fmt.Sprintf(`{"role":"assistant","time":{"completed":%d},"tokens":{"output":1000}}`, now.UnixMilli()))
	got, err := r.ReadTokenUsage(t.Context(), time.Time{}, now)
	key := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: "/work/demo"}
	if err != nil || len(got) != 1 || got[key].Total != 1055 {
		t.Fatalf("expected V2 usage only, got %+v, %v", got, err)
	}
}

func addV1Schema(t *testing.T, db *sql.DB, created time.Time) {
	t.Helper()
	execute(t, db, "PRAGMA journal_mode=WAL")
	execute(t, db, `
		CREATE TABLE session(id TEXT PRIMARY KEY, directory TEXT NOT NULL, time_created INTEGER NOT NULL);
		CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT NOT NULL, time_created INTEGER NOT NULL, data TEXT NOT NULL);
		CREATE TABLE part(id TEXT PRIMARY KEY, message_id TEXT NOT NULL, session_id TEXT NOT NULL, time_created INTEGER NOT NULL, data TEXT NOT NULL);
		CREATE INDEX part_message_idx ON part(message_id);
		INSERT INTO session VALUES ('main','/work/demo',?);
	`, created.UnixMilli())
}

func usageFixture(t *testing.T) (*sql.DB, *SessionRepository) {
	t.Helper()
	db, path := fixture(t, true)
	return db, NewSessionRepository(path)
}
