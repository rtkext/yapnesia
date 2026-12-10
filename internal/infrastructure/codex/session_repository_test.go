package codex_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/codex"
)

const conversation = `{"type":"turn_context","payload":{"model":"gpt-5.6"}}
{"type":"event_msg","payload":{"type":"user_message","message":"List files"}}
{"timestamp":"2026-12-02T10:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"List files"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"shell","call_id":"call-1","arguments":"{\"cmd\":\"ls\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"call-1","output":{"stdout":"a.go"}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Found a.go."}]}}
`

func header(id, date, cwd string) string {
	return fmt.Sprintf(`{"timestamp":"%sT10:00:00Z","type":"session_meta","payload":{"id":"%s","cwd":"%s"}}`+"\n", date, id, cwd)
}

func writeRollout(t testing.TB, home, relativePath, content string) {
	t.Helper()
	path := filepath.Join(home, relativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryListAndGet(t *testing.T) {
	home := t.TempDir()
	active := header("new", "2026-12-02", "/repos/active") + conversation
	writeRollout(t, home, "sessions/2026/12/02/rollout-new.jsonl", active)
	writeRollout(t, home, "archived_sessions/rollout-old.jsonl", header("old", "2026-12-01", "/repos/old")+
		`{"type":"event_msg","payload":{"type":"user_message","message":"Earlier request"}}`+"\n")
	writeRollout(t, home, "archived_sessions/rollout-new.jsonl", header("new", "2026-12-02", "/repos/archive"))
	repo := codex.NewSessionRepository(home)

	items, err := repo.List(t.Context())
	wantRef := entity.SessionRef{Source: entity.SessionSourceCodex, ID: "new"}
	if err != nil || len(items) != 2 || items[0].Ref != wantRef || items[0].CWD != "/repos/active" || items[0].SizeBytes != int64(len(active)) || items[1].Ref.ID != "old" {
		t.Fatalf("list = %+v, %v", items, err)
	}

	got, err := repo.Get(t.Context(), "new")
	if err != nil {
		t.Fatal(err)
	}
	wantMeta := entity.SessionMetadata{Ref: wantRef, CWD: "/repos/active", Model: "gpt-5.6", SizeBytes: int64(len(active)),
		StartedAt: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC), ModifiedAt: time.Date(2026, 12, 2, 10, 0, 1, 0, time.UTC)}
	wantEntries := []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Timestamp: time.Date(2026, 12, 2, 10, 0, 1, 0, time.UTC), Role: "user", Text: "List files"},
		{Kind: entity.SessionEntryToolCall, ToolName: "shell", CallID: "call-1", Text: `{"cmd":"ls"}`},
		{Kind: entity.SessionEntryToolResult, CallID: "call-1", Text: `{"stdout":"a.go"}`},
		{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "Found a.go."},
	}
	if got.Metadata != wantMeta || !reflect.DeepEqual(got.Entries, wantEntries) {
		t.Fatalf("inspection = %+v; want %+v, %+v", got, wantMeta, wantEntries)
	}
}

func TestRepositoryListsByLatestRecordedActivityRatherThanStartOrFileMtime(t *testing.T) {
	home := t.TempDir()
	record := func(ts string) string {
		return fmt.Sprintf(`{"timestamp":"%s","type":"turn_context","payload":{}}`+"\n", ts)
	}
	const older = "sessions/rollout-resumed.jsonl"
	const newer = "sessions/rollout-newer.jsonl"
	// A saved name ends title sampling early but must not hide a later event in the journal.
	writeRollout(t, home, "session_index.jsonl", `{"id":"resumed","thread_name":"Back to work"}`+"\n")
	writeRollout(t, home, older, header("resumed", "2026-11-26", "/repo")+
		`{"type":"future_event","payload":"`+strings.Repeat("x", 1<<20)+`"}`+"\n"+
		record("2026-12-02T11:00:00Z")+record("2026-12-02T10:57:00Z"))
	writeRollout(t, home, newer, header("newer", "2026-12-01", "/repo")+
		record("2026-12-01T10:17:00Z")+
		`{"timestamp":"2026-12-15T11:00:00Z","payload":{}}`+"\n"+
		`{"timestamp":"2026-12-14T11:00:00Z","type":"turn_context"`)
	// Copying/touching a rollout does not make it the most active session.
	touched := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(home, newer), touched, touched); err != nil {
		t.Fatal(err)
	}

	rows, err := codex.NewSessionRepository(home).List(t.Context())
	if err != nil || len(rows) != 2 || rows[0].Ref.ID != "resumed" || rows[1].Ref.ID != "newer" {
		t.Fatalf("list = %+v, %v; want resumed before newer", rows, err)
	}
}

func TestRepositoryWithMissingHistory(t *testing.T) {
	repo := codex.NewSessionRepository(filepath.Join(t.TempDir(), "not-installed"))
	if rows, err := repo.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("list = %+v, %v", rows, err)
	}
	if _, err := repo.Get(t.Context(), "missing"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("get missing: %v", err)
	}
}

func TestRepositoryRefreshChecksOnlyTheSelectedRollout(t *testing.T) {
	home := t.TempDir()
	path := "sessions/rollout-selected.jsonl"
	initial := header("selected", "2026-12-02", "/repo")
	writeRollout(t, home, path, initial)
	repo := codex.NewSessionRepository(home)
	detail, err := repo.Get(t.Context(), "selected")
	if err != nil {
		t.Fatal(err)
	}

	// A catalog scan would fail on this unrelated rollout.
	writeRollout(t, home, "sessions/rollout-unrelated.jsonl", "not a rollout\n")
	if got, err := repo.Refresh(t.Context(), "selected", detail.Revision); err != nil || got != nil {
		t.Fatalf("unchanged rollout returned %+v, %v", got, err)
	}
	writeRollout(t, home, path, initial+conversation)
	got, err := repo.Refresh(t.Context(), "selected", detail.Revision)
	if err != nil || got == nil || got.Revision == detail.Revision || len(got.Entries) != 4 {
		t.Fatalf("changed rollout returned %+v, %v", got, err)
	}
}

func TestRepositoryListDoesNotReadTranscript(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-current.jsonl", header("current", "2026-12-02", "/repo")+"not json\n")
	repo := codex.NewSessionRepository(home)
	if rows, err := repo.List(t.Context()); err != nil || len(rows) != 1 {
		t.Fatalf("list = %+v, %v", rows, err)
	}
	if _, err := repo.Get(t.Context(), "current"); err == nil || !strings.Contains(err.Error(), "rollout-current.jsonl:2") {
		t.Fatalf("get with malformed record: %v", err)
	}
}

func TestRepositoryIgnoresIncompleteTail(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-current.jsonl", header("current", "2026-12-02", "/repo")+conversation+`{"type":"response_`)
	got, err := codex.NewSessionRepository(home).Get(t.Context(), "current")
	if err != nil || len(got.Entries) != 4 || got.Entries[3].Text != "Found a.go." {
		t.Fatalf("get with incomplete tail = %+v, %v", got, err)
	}
}

func TestRepositorySkipsSymlinks(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	writeRollout(t, outside, "rollout-outside.jsonl", header("outside", "2026-12-02", "/outside")+conversation)
	writeRollout(t, home, "sessions/rollout-inside.jsonl", header("inside", "2026-12-02", "/inside")+conversation)
	for link, target := range map[string]string{
		"sessions/rollout-link.jsonl": filepath.Join(outside, "rollout-outside.jsonl"),
		"archived_sessions":           outside,
	} {
		if err := os.Symlink(target, filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	repo := codex.NewSessionRepository(home)
	if rows, err := repo.List(t.Context()); err != nil || len(rows) != 1 || rows[0].Ref.ID != "inside" {
		t.Fatalf("list = %+v, %v", rows, err)
	}
}

func TestRepositoryHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	repo := codex.NewSessionRepository(t.TempDir())
	if _, err := repo.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("list after cancellation: %v", err)
	}
}

func BenchmarkRepositoryList4096(b *testing.B) {
	home := b.TempDir()
	const count = 4096
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("%04d", i)
		path := fmt.Sprintf("sessions/2026/11/%02d/rollout-%s.jsonl", i%28+1, id)
		writeRollout(b, home, path, header(id, "2026-11-01", "/bench")+conversation)
	}
	repo := codex.NewSessionRepository(home)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if rows, err := repo.List(b.Context()); err != nil || len(rows) != count {
			b.Fatalf("list = %d rows, %v", len(rows), err)
		}
	}
	b.ReportMetric(float64(b.N*count)/b.Elapsed().Seconds(), "files/s")
}

func TestRepositoryRejectsMalformedResponseItem(t *testing.T) {
	home := t.TempDir()
	path := "sessions/rollout-current.jsonl"
	stub := header("current", "2026-12-02", "/repo")
	for _, payload := range []string{"null", "{}"} {
		writeRollout(t, home, path, stub+`{"type":"response_item","payload":`+payload+"}\n")
		if _, err := codex.NewSessionRepository(home).Get(t.Context(), "current"); err == nil {
			t.Fatalf("Get accepted response_item with payload %s", payload)
		}
	}
	writeRollout(t, home, path, stub+`{"type":"response_item","payload":{"type":"future_event"}}`+"\n"+conversation)
	if got, err := codex.NewSessionRepository(home).Get(t.Context(), "current"); err != nil || len(got.Entries) != 4 {
		t.Fatalf("future subtype: got %+v, %v", got, err)
	}
}

func BenchmarkRepositoryGet8192(b *testing.B) {
	const count = 8192
	home := b.TempDir()
	message := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` +
		strings.Repeat("x", 384) + `"}]}}` + "\n"
	content := header("inspect", "2026-12-02", "/bench") + strings.Repeat(message, count)
	writeRollout(b, home, "sessions/rollout-inspect.jsonl", content)
	repo := codex.NewSessionRepository(home)
	b.SetBytes(int64(len(content)))
	b.ReportAllocs()
	for b.Loop() {
		inspection, err := repo.Get(b.Context(), "inspect")
		if err != nil || len(inspection.Entries) != count {
			b.Fatalf("inspect = %d entries, %v; want %d", len(inspection.Entries), err, count)
		}
	}
}

func TestLocatedInspectionOpensOnlyTheSelectedRollout(t *testing.T) {
	home := t.TempDir()
	const selected = "sessions/rollout-target.jsonl"
	writeRollout(t, home, selected, header("target", "2026-12-03", "/project")+conversation)
	// The initial indexed preview must not scan unrelated, malformed journals.
	writeRollout(t, home, "sessions/rollout-broken.jsonl", "not json\n")
	repo := codex.NewSessionRepository(home)
	got, err := repo.GetLocated(t.Context(), "target", selected)
	if err != nil || len(got.Entries) != 4 || got.Metadata.CWD != "/project" {
		t.Fatalf("located inspection = %+v, %v", got, err)
	}
	if _, err := repo.GetLocated(t.Context(), "other", selected); err == nil {
		t.Fatal("accepted a path that belongs to another session ID")
	}
	if _, err := repo.GetLocated(t.Context(), "target", "../rollout-target.jsonl"); err == nil {
		t.Fatal("accepted a locator outside the provider root")
	}
}
