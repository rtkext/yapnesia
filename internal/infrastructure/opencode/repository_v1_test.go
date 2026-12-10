package opencode

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"
)

func TestV1RepositoryReadsSearchesAndRefreshesNormalizedTranscript(t *testing.T) {
	db, r := v1RepositoryFixture(t)
	ctx := t.Context()
	list, err := r.List(ctx)
	if err != nil || len(list) != 2 || list[0].Ref.ID != "ses_child" || !list[0].IsSubagent ||
		list[0].ParentRef.ID != "ses_main" || list[1].Title != "Real prompt" ||
		list[1].CWD != "/work/v1" || list[1].Model != "openrouter/demo" {
		t.Fatalf("V1 catalog: %+v, %v", list, err)
	}
	recent, err := r.RecentSessionUsage(ctx, millis(100), millis(140))
	if err != nil || len(recent) != 2 || recent[0].ParentTitle != "Real prompt" || recent[1].Session.Title != "Real prompt" {
		t.Fatalf("V1 rate groups lost the clean fallback title: %+v, %v", recent, err)
	}
	got, err := r.Get(ctx, "ses_main")
	if err != nil {
		t.Fatal(err)
	}
	var texts, roles []string
	for _, entry := range got.Entries {
		texts = append(texts, entry.Text)
		roles = append(roles, entry.Role)
	}
	if got.Metadata.Title != "Real prompt" || got.Metadata.ModifiedAt.UnixMilli() != 125 ||
		len(got.Entries) == 0 || got.Entries[0].Timestamp.UnixMilli() != 110 ||
		!slices.Equal(texts, []string{"Real prompt", "Visible reply", `{"file":"README"}`, "Result"}) ||
		!slices.Equal(roles, []string{"user", "assistant", "assistant", "tool"}) ||
		got.Entries[2].ToolName != "read" || got.Entries[3].CallID != "call-1" {
		t.Fatalf("V1 transcript: %+v", got.Entries)
	}
	hits, err := r.MatchTranscripts(ctx, []string{"ses_main", "ses_child"}, func(entry entity.SessionEntry) bool {
		return strings.Contains(entry.Text, "Visible") || strings.Contains(entry.Text, "INJECTED")
	})
	if err != nil || !slices.Equal(hits, []string{"ses_main"}) {
		t.Fatalf("V1 search = %v, %v", hits, err)
	}
	noisy, err := r.MatchTranscripts(ctx, []string{"ses_main"}, func(entry entity.SessionEntry) bool {
		return strings.Contains(entry.Text, "INJECTED")
	})
	if err != nil || len(noisy) != 0 {
		t.Fatalf("search exposed filtered parts: %v, %v", noisy, err)
	}
	if changed, err := r.Refresh(ctx, "ses_main", got.Revision); err != nil || changed != nil {
		t.Fatalf("unchanged V1 revision = %+v, %v", changed, err)
	}
	execute(t, db, "UPDATE part SET data=?,time_updated=9001 WHERE id='prt_5'", `{"type":"text","text":"Updated reply"}`)
	if changed, err := r.Refresh(ctx, "ses_main", got.Revision); err != nil || changed == nil || changed.Entries[1].Text != "Updated reply" {
		t.Fatalf("V1 part revision = %+v, %v", changed, err)
	}
	if _, err := r.Get(ctx, "not-found"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("missing V1 session returned %v", err)
	}
}

func TestV1ResumePreservesTheStoreWithoutV2Flags(t *testing.T) {
	_, r := v1RepositoryFixture(t)
	t.Setenv("OPENCODE_DB", r.path)
	t.Setenv("XDG_DATA_HOME", "")
	cmd, err := r.ResumeCommand("ses_main")
	if err != nil || cmd.Executable != "opencode" || !slices.Equal(cmd.Args, []string{"--session", "ses_main"}) ||
		!slices.Equal(cmd.Env, []string{"OPENCODE_DB=" + r.path}) {
		t.Fatalf("V1 resume = %+v, %v", cmd, err)
	}
	if _, err := r.ResumeCommand("ses_only_in_previous_store"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("resume did not reject a stale session: %v", err)
	}
	if _, err := NewSessionRepository(filepath.Join(t.TempDir(), "missing.db")).ResumeCommand("ses_main"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("resume did not reject a missing store: %v", err)
	}
}

func TestV1ResumeTargetsTheManuallyConfiguredSQLiteFile(t *testing.T) {
	_, fixture := v1RepositoryFixture(t)
	t.Setenv("OPENCODE_DB", "")
	t.Setenv("XDG_DATA_HOME", "")
	r := configuredSessions(providerconfig.NewRuntime(entity.ProviderStartupSettings{
		Paths: entity.ProviderSettings{entity.SessionSourceOpenCode: {SessionsPath: fixture.path}},
	}))
	cmd, err := r.ResumeCommand("ses_main")
	if err != nil || !slices.Equal(cmd.Args, []string{"--session", "ses_main"}) ||
		!slices.Equal(cmd.Env, []string{"OPENCODE_DB=" + fixture.path}) {
		t.Fatalf("V1 resume = %+v, %v; want the manually configured DB", cmd, err)
	}
}

func TestLegacyHistoryIsFallbackForTheDefaultStoreOnly(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_DATA_HOME", "agent-data")
	t.Setenv("OPENCODE_DB", "")
	for path, content := range map[string]string{
		"session/project/ses_old.json": `{"id":"ses_old","projectID":"project","directory":"/work/old","time":{"created":100,"updated":110}}`,
		"message/ses_old/msg_old.json": `{"id":"msg_old","sessionID":"ses_old","role":"user","time":{"created":110}}`,
		"part/msg_old/prt_old.json":    `{"id":"prt_old","messageID":"msg_old","sessionID":"ses_old","type":"text","text":"Archived prompt"}`,
	} {
		path = filepath.Join("agent-data", "opencode", "storage", filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := configuredSessions(providerconfig.NewRuntime(entity.ProviderStartupSettings{}))
	if r.IndexScope() == NewSessionRepository(r.path).IndexScope() {
		t.Fatal("an explicit DB must not see the index for a store with legacy fallback")
	}
	list, err := r.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Ref.ID != "ses_old" || list[0].Title != "Archived prompt" {
		t.Fatalf("legacy fallback = %+v, %v", list, err)
	}
	cmd, err := r.ResumeCommand("ses_old")
	if err != nil || !slices.Equal(cmd.Args, []string{"--session", "ses_old"}) ||
		!slices.Equal(cmd.Env, []string{"XDG_DATA_HOME=" + filepath.Join(dir, "agent-data")}) {
		t.Fatalf("legacy resume = %+v, %v", cmd, err)
	}
	t.Setenv("OPENCODE_DB", "other.db")
	other := configuredSessions(providerconfig.NewRuntime(entity.ProviderStartupSettings{}))
	list, err = other.List(t.Context())
	if err != nil || len(list) != 0 {
		t.Fatalf("explicit SQLite must not read the default archive: %+v, %v", list, err)
	}
	// A SQLite database takes precedence over leftover JSON, even when it is empty.
	db, err := sql.Open("sqlite", r.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	execute(t, db, `CREATE TABLE session(id TEXT, parent_id TEXT, directory TEXT, title TEXT,time_created INT,time_updated INT);
		CREATE TABLE message(id TEXT, session_id TEXT, time_created INT, data TEXT);
		CREATE TABLE part(id TEXT, message_id TEXT, session_id TEXT, data TEXT);`)
	if list, err = r.List(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("SQLite must take precedence over leftover JSON: %+v, %v", list, err)
	}
}

func v1RepositoryFixture(t *testing.T) (*sql.DB, *SessionRepository) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	execute(t, db, `
		PRAGMA journal_mode=WAL;
		CREATE TABLE session(id TEXT PRIMARY KEY, parent_id TEXT, directory TEXT NOT NULL, title TEXT NOT NULL, time_created INTEGER NOT NULL,time_updated INTEGER NOT NULL);
		CREATE TABLE message(id TEXT PRIMARY KEY, session_id TEXT NOT NULL, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL);
		CREATE TABLE part(id TEXT PRIMARY KEY, message_id TEXT NOT NULL, session_id TEXT NOT NULL, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL, data TEXT NOT NULL);
		INSERT INTO session VALUES ('ses_main',NULL,'/work/v1','',100,125), ('ses_child','ses_main','/work/v1','Child',100,130), ('ses_empty',NULL,'/work/v1','',100,100);
		INSERT INTO message VALUES
			('msg_1','ses_main',110,110,'{"role":"user"}'),
			('msg_2','ses_main',120,125,'{"role":"assistant","providerID":"openrouter","modelID":"demo"}'),
			('msg_3','ses_child',130,130,'{"role":"user"}'),
			('msg_4','ses_empty',100,100,'{"role":"system"}');
		INSERT INTO part VALUES
			('prt_0','msg_1','ses_main',110,110,'{"type":"text","text":"<system-reminder>INJECTED context-only</system-reminder>"}'),
			('prt_1','msg_1','ses_main',110,110,'{"type":"text","text":"INJECTED synthetic","synthetic":true}'),
			('prt_2','msg_1','ses_main',110,110,'{"type":"text","text":"INJECTED ignored","ignored":true}'),
			('prt_3','msg_1','ses_main',9000,9000,'{"type":"text","text":"<hook_result>INJECTED context</hook_result>Real prompt"}'),
			('prt_4','msg_2','ses_main',120,125,'{"type":"reasoning","text":"INJECTED reasoning"}'),
			('prt_5','msg_2','ses_main',121,125,'{"type":"text","text":"Visible reply"}'),
			('prt_6','msg_2','ses_main',123,125,'{"type":"tool","tool":"read","callID":"call-1","state":{"status":"completed","input":{"file":"README"},"output":"Result"}}'),
			('prt_7','msg_3','ses_child',130,130,'{"type":"text","text":"Child prompt"}');
	`)
	return db, NewSessionRepository(path)
}
