package antigravity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"
)

const (
	appID    = "00000000-0000-4000-8000-000000000001"
	cliID    = "00000000-0000-4000-8000-000000000002"
	childID  = "00000000-0000-4000-8000-000000000003"
	orphanID = "00000000-0000-4000-8000-000000000004"
)

func summaryFixture(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id TEXT PRIMARY KEY, title TEXT, preview TEXT, last_modified_time DATETIME,
		workspace_uris TEXT, parent_conversation_id TEXT, nesting_depth INTEGER
	)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func addSummary(t *testing.T, db *sql.DB, id, title, preview, workspace, parent string, depth int) {
	t.Helper()
	_, err := db.Exec("INSERT INTO conversation_summaries VALUES (?,?,?,?,?,?,?)", id, title, preview,
		"2026-12-03 15:02:01.123456789+00:00", workspace, parent, depth)
	if err != nil {
		t.Fatal(err)
	}
}

func writeTranscript(t *testing.T, home, id, name, contents string) string {
	t.Helper()
	path := filepath.Join(home, "brain", id, ".system_generated", "logs", name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func inputLine(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "USER_INPUT", "source": "USER_EXPLICIT",
		"step_index": 0, "created_at": "2026-12-03T15:00:00Z", "status": "DONE", "content": text})
	return string(b) + "\n"
}

func TestCatalogSeparatesAppAndNativeCLISessions(t *testing.T) {
	app, cli := t.TempDir(), t.TempDir()
	appDB, cliDB := summaryFixture(t, app), summaryFixture(t, cli)
	addSummary(t, appDB, appID, "Desktop work", "", `["file:///work/project%20one"]`, "", 0)
	addSummary(t, appDB, cliID, "CLI mirror", "", `["file:///wrong/path"]`, "", 0)
	addSummary(t, appDB, orphanID, "No actual history", "", "", "", 0)
	addSummary(t, cliDB, cliID, "", "", `["file:///work/cli"]`, "", 0)
	addSummary(t, cliDB, childID, "Child", "", `["file:///one","file://remote/two"]`, cliID, 1)
	addSummary(t, cliDB, "invalid-not-a-uuid", "Invalid", "", "", "", 0)
	writeTranscript(t, app, appID, "transcript.jsonl", inputLine("Desktop text"))
	writeTranscript(t, cli, appID, "transcript.jsonl", inputLine("Leftover copy without a CLI summary"))
	writeTranscript(t, app, cliID, "transcript.jsonl", inputLine("Older copied transcript"))
	writeTranscript(t, cli, cliID, "transcript_full.jsonl", inputLine("<USER_REQUEST>Actual CLI prompt</USER_REQUEST><ADDITIONAL_METADATA>hidden</ADDITIONAL_METADATA>"))
	writeTranscript(t, cli, childID, "transcript.jsonl", inputLine("Follow-up"))

	appRepo := NewRepository(entity.SessionSourceAntigravity, app, cli)
	appRows, err := appRepo.List(t.Context())
	if err != nil || len(appRows) != 1 || appRows[0].Ref.ID != appID || appRows[0].CWD != "/work/project one" || appRows[0].ModifiedAt.IsZero() {
		t.Fatalf("app catalog = %+v, %v", appRows, err)
	}
	cliRepo := NewRepository(entity.SessionSourceAntigravityCLI, cli, "")
	rows, err := cliRepo.List(t.Context())
	if err != nil || len(rows) != 2 || rows[0].Ref.ID != cliID || rows[0].Title != "Actual CLI prompt" || rows[0].CWD != "/work/cli" ||
		!rows[1].IsSubagent || rows[1].ParentRef != rows[0].Ref || rows[1].CWD != "/one" {
		t.Fatalf("cli catalog = %+v, %v", rows, err)
	}
}

func TestInspectionAndSearchUseOneTranscript(t *testing.T) {
	home := t.TempDir()
	db := summaryFixture(t, home)
	addSummary(t, db, cliID, "Title", "", `["file:///work/repo"]`, "", 0)
	body := inputLine("<USER_REQUEST>Find <tag>literal</tag></USER_REQUEST><ADDITIONAL_METADATA>secret preamble</ADDITIONAL_METADATA>") +
		`{"type":"SYSTEM_MESSAGE","source":"SYSTEM","step_index":1,"content":"secret preamble"}` + "\n"
	writeTranscript(t, home, cliID, "transcript.jsonl", body)
	writeTranscript(t, home, cliID, "transcript_full.jsonl", inputLine("secondary copy"))
	r := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	ctx := t.Context()
	got, err := r.Get(ctx, cliID)
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Text != "Find <tag>literal</tag>" || got.Revision == "" {
		t.Fatalf("inspection = %+v, %v", got, err)
	}
	hits, err := r.MatchTranscripts(ctx, []string{cliID}, func(e entity.SessionEntry) bool {
		return strings.Contains(e.Text, "secret preamble") || strings.Contains(e.Text, "secondary copy")
	})
	if err != nil || len(hits) != 0 {
		t.Fatalf("search used a different source or exposed the preamble: %v, %v", hits, err)
	}
	hits, err = r.MatchTranscripts(ctx, []string{cliID}, func(e entity.SessionEntry) bool { return e.Text == got.Entries[0].Text })
	if err != nil || !reflect.DeepEqual(hits, []string{cliID}) {
		t.Fatalf("normalized text didn't match: %v, %v", hits, err)
	}
	if result, err := r.Refresh(ctx, cliID, got.Revision); err != nil || result != nil {
		t.Fatalf("unchanged refresh = %+v, %v", result, err)
	}
	if _, err := db.Exec("UPDATE conversation_summaries SET title='Renamed' WHERE conversation_id=?", cliID); err != nil {
		t.Fatal(err)
	}
	if result, err := r.Refresh(ctx, cliID, got.Revision); err != nil || result == nil || result.Metadata.Title != "Renamed" {
		t.Fatalf("renamed refresh = %+v, %v", result, err)
	}
}

func TestIndexBatchesResumeAndDoNotCountSkippedRowsAsFree(t *testing.T) {
	home := t.TempDir()
	db := summaryFixture(t, home)
	addSummary(t, db, appID, "Missing transcript and db", "", "", "", 0)
	addSummary(t, db, cliID, "CLI", "", "", "", 0)
	writeTranscript(t, home, cliID, "transcript.jsonl", inputLine("Searchable message"))
	r := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	ctx := t.Context()
	first, err := r.ReadCatalogBatch(ctx, "", 1)
	if err != nil || len(first.Upserts) != 0 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("first candidate was skipped but must consume the limit: %+v, %v", first, err)
	}
	restarted := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	second, err := restarted.ReadCatalogBatch(ctx, first.NextCursor, 1)
	if err != nil || len(second.Upserts) != 1 || second.Upserts[0].Metadata.Ref.ID != cliID || second.NextCursor == first.NextCursor {
		t.Fatalf("catalog resume = %+v, %v", second, err)
	}
	a, err := r.ReadTranscriptBatch(ctx, "", 1)
	if err != nil || !a.HasMore || len(a.Upserts) != 0 {
		t.Fatalf("transcript first page = %+v, %v", a, err)
	}
	b, err := restarted.ReadTranscriptBatch(ctx, a.NextCursor, 1)
	inspection, inspectErr := r.Get(ctx, cliID)
	if err != nil || inspectErr != nil || len(b.Upserts) != 1 ||
		!reflect.DeepEqual(inspection.Entries, b.Upserts[0].Entries) || inspection.Revision != b.Upserts[0].Revision {
		t.Fatalf("index and inspection disagree: %+v, %+v, %v, %v", b, inspection, err, inspectErr)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	stopped, err := restarted.ReadCatalogBatch(canceled, second.NextCursor, 1)
	if !errors.Is(err, context.Canceled) || stopped.NextCursor != second.NextCursor || len(stopped.Upserts) != 0 {
		t.Fatalf("cancellation advanced checkpoint: %+v, %v", stopped, err)
	}
	for _, contents := range []string{"{broken record}\n", inputLine("Complete record") + `{"step_index":`} {
		writeTranscript(t, home, cliID, "transcript.jsonl", contents)
		failed, err := restarted.ReadTranscriptBatch(ctx, a.NextCursor, 1)
		if err == nil || failed.NextCursor != a.NextCursor || len(failed.Upserts) != 0 {
			t.Fatalf("error should preserve checkpoint and old projection: %+v, %v", failed, err)
		}
	}
}

func TestCatalogCursorAdvancesPastMalformedSQLiteKey(t *testing.T) {
	home := t.TempDir()
	db := summaryFixture(t, home)
	if _, err := db.Exec("INSERT INTO conversation_summaries(conversation_id) VALUES (CAST(X'FF' AS TEXT))"); err != nil {
		t.Fatal(err)
	}
	r := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	skipped, err := r.ReadCatalogBatch(t.Context(), "", 1)
	if err != nil || !skipped.HasMore || len(skipped.Upserts) != 0 {
		t.Fatalf("malformed candidate = %+v, %v", skipped, err)
	}
	end, err := r.ReadCatalogBatch(t.Context(), skipped.NextCursor, 1)
	if err != nil || end.HasMore || len(end.Upserts) != 0 {
		t.Fatalf("end of catalog = %+v, %v", end, err)
	}
}

func TestInspectionRefusesTranscriptSymlink(t *testing.T) {
	home := t.TempDir()
	db := summaryFixture(t, home)
	addSummary(t, db, cliID, "CLI", "", "", "", 0)
	target := writeTranscript(t, t.TempDir(), cliID, "transcript.jsonl", inputLine("external text"))
	path := filepath.Join(home, "brain", cliID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	inspection, err := r.Get(t.Context(), cliID)
	if err == nil || len(inspection.Entries) != 0 {
		t.Fatalf("external transcript accepted: %+v, %v", inspection, err)
	}
}

func TestCatalogReadsWALWithoutCreatingNativeSidecars(t *testing.T) {
	home := t.TempDir()
	db := summaryFixture(t, home)
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	addSummary(t, db, cliID, "From WAL", "", "", "", 0)
	writeTranscript(t, home, cliID, "transcript.jsonl", inputLine("CLI"))
	r := NewRepository(entity.SessionSourceAntigravityCLI, home, "")
	assertSession := func() {
		t.Helper()
		rows, err := r.List(t.Context())
		if err != nil || len(rows) != 1 || rows[0].Title != "From WAL" {
			t.Fatalf("catalog = %+v, %v", rows, err)
		}
	}
	assertSession() // The row is visible even before the writer checkpoints it.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	assertSession()
	for _, suffix := range []string{"-shm", "-wal"} {
		if _, err := os.Lstat(filepath.Join(home, catalogFile+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("catalog reader left behind %s: %v", suffix, err)
		}
	}
}
