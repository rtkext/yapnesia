package opencode

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestV1LastPromptAtUsesHumanTextNotInjectedPartsOrForkCopies(t *testing.T) {
	db, r := v1ActivityDB(t)
	execute(t, db, "INSERT INTO session VALUES('main',NULL,'/work/demo','',?,?),('fork',NULL,'/work/demo','Fork',?,?)",
		v1ActivityTime(-300), v1ActivityTime(0), v1ActivityTime(-15), v1ActivityTime(0))

	for _, row := range []struct {
		id, session, role, part string
		seconds                 int
	}{
		{"actual", "main", "user", `{"type":"text","text":"<system-reminder>Context</system-reminder>Fix it"}`, -120},
		{"copy", "fork", "user", `{"type":"text","text":"Copied from a deleted session"}`, -50},
		{"synthetic", "main", "user", `{"type":"text","text":"Continue","synthetic":true}`, -40},
		{"ignored", "main", "user", `{"type":"text","text":"Hidden","ignored":true}`, -30},
		{"context-only", "main", "user", `{"type":"text","text":"<system-reminder>Context</system-reminder>"}`, -20},
		{"assistant", "main", "assistant", `{"type":"text","text":"Assistant reply"}`, -10},
	} {
		stamp := v1ActivityTime(row.seconds)
		execute(t, db, "INSERT INTO message VALUES(?,?,?,?,?)", row.id, row.session, stamp, stamp, fmt.Sprintf(`{"role":%q}`, row.role))
		// Copied parts may get fresh timestamps; activity uses the timestamp of the original message.
		execute(t, db, "INSERT INTO part VALUES(?,?,?,?,?,?)", row.id+"-part", row.id, row.session, v1ActivityTime(0), v1ActivityTime(0), row.part)
	}

	want := fixtureNow().Add(-2 * time.Minute)
	if got := r.LastPromptAt(t.Context()); !got.Equal(want) {
		t.Fatalf("LastPromptAt = %s; want %s", got, want)
	}
}

func TestV1RecentSessionUsageCountsFreshStepsAndCompletedFallbacks(t *testing.T) {
	db, r := v1ActivityDB(t)
	execute(t, db, "INSERT INTO session VALUES('main',NULL,'/work/demo','Main title',?,?),('child','main','/work/demo','Child',?,?),('unknown',NULL,'/work/other','Unknown',?,?)",
		v1ActivityTime(-600), v1ActivityTime(0), v1ActivityTime(-60), v1ActivityTime(-10), v1ActivityTime(-600), v1ActivityTime(-5))
	message := func(id, session string, at int, completed string, tokens string) {
		t.Helper()
		execute(t, db, "INSERT INTO message VALUES(?,?,?,?,?)", id, session, v1ActivityTime(at), v1ActivityTime(at),
			fmt.Sprintf(`{"role":"assistant","providerID":"openrouter","modelID":"demo","time":{"completed":%s},"tokens":%s}`, completed, tokens))
	}
	finished := func(at int) string { return fmt.Sprint(v1ActivityTime(at)) }
	step := func(id, message, session string, at int, tokens string) {
		t.Helper()
		stamp := v1ActivityTime(at)
		execute(t, db, "INSERT INTO part VALUES(?,?,?,?,?,?)", id, message, session, stamp, stamp,
			fmt.Sprintf(`{"type":"step-finish","tokens":%s}`, tokens))
	}

	message("multi", "main", -350, finished(-120), `{"output":999}`)
	step("first", "multi", "main", -300, `{"input":10,"output":20,"reasoning":3,"cache":{"read":40,"write":5},"total":75}`)
	step("second", "multi", "main", -120, `{"output":7,"reasoning":2,"cache":{"read":15,"write":3}}`)
	message("fallback", "main", -90, finished(0), `{"input":4,"output":5,"reasoning":1}`)
	message("old-step", "main", -350, finished(-100), `{"output":999}`)
	step("outside-window", "old-step", "main", -301, `{"output":999}`)
	message("pending", "main", -30, "null", `{"output":999}`)
	message("pending-with-step", "main", -30, "null", `{"output":999}`)
	step("finished-step", "pending-with-step", "main", -20, `{"output":9}`)
	message("future", "main", -3, finished(1), `{"output":999}`)
	message("copied", "child", -90, finished(-50), `{"output":999}`)
	step("copied-step", "copied", "child", -45, `{"output":999}`)
	message("cache-only", "child", -40, finished(-30), `{"cache":{"read":100},"total":100}`)
	message("not-measured", "unknown", -30, finished(-20), `{}`)

	now := fixtureNow()
	rows, err := r.RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil || len(rows) != 3 {
		t.Fatalf("recent usage: %+v, %v", rows, err)
	}
	if row := rows[0]; row.Session.Ref.ID != "main" || row.Session.Model != "openrouter/demo" || row.Session.CWD != "/work/demo" ||
		row.TokensPerHour == nil || *row.TokensPerHour != (35+12+10+9)*12 {
		t.Fatalf("main usage: %+v", row)
	}
	if row := rows[1]; row.Session.Ref.ID != "unknown" || row.TokensPerHour != nil {
		t.Fatalf("unknown usage: %+v", row)
	}
	if row := rows[2]; row.Session.Ref.ID != "child" || !row.Session.IsSubagent || row.Session.ParentRef.ID != "main" ||
		row.ParentTitle != "Main title" || row.TokensPerHour == nil || *row.TokensPerHour != 0 {
		t.Fatalf("child usage: %+v", row)
	}
}

func v1ActivityTime(seconds int) int64 {
	return fixtureNow().Add(time.Duration(seconds) * time.Second).UnixMilli()
}

func v1ActivityDB(t *testing.T) (*sql.DB, *SessionRepository) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	execute(t, db, `
		CREATE TABLE session(id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT, title TEXT, time_created INTEGER, time_updated INTEGER);
		CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, time_updated INTEGER, data TEXT);
		CREATE TABLE part(id TEXT PRIMARY KEY, message_id TEXT, session_id TEXT, time_created INTEGER, time_updated INTEGER, data TEXT);
	`)
	return db, NewSessionRepository(path)
}
