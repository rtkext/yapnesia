package kimi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func put(t testing.TB, home, name, data string) {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionHistoryAndInspection(t *testing.T) {
	home := t.TempDir()
	put(t, home, "session_index.jsonl", `{"sessionId":"one","sessionDir":"sessions/work/one","workDir":"/projects/app"}`+"\n"+`{"sessionId":"bad","sessionDir":"../outside/bad","workDir":"/untrusted"}`+"\n"+`{"unfinished`)
	put(t, home, "sessions/work/one/state.json", `{"title":"A Kimi session","createdAt":1795900000000,"updatedAt":1795900001000}`)
	main := "sessions/work/one/agents/main/wire.jsonl"
	wire := `{"type":"context.append_message","time":1795900000000,"message":{"role":"user","content":[{"type":"text","text":"How does it work?"}]}}` + "\n" + `{"type":"context.append_loop_event","time":1795900001000,"event":{"type":"content.part","stepUuid":"s","part":{"type":"text","text":"It works."}}}` + "\n"
	put(t, home, main, wire)
	put(t, home, "sessions/work/one/agents/agent-1/wire.jsonl", wire)
	ctx := t.Context()
	r := NewSessionRepository(home)
	rows, err := r.List(ctx)
	if err != nil || len(rows) != 2 || rows[0].Title != "A Kimi session" || rows[0].CWD != "/projects/app" || rows[1].ParentRef != rows[0].Ref {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	session, err := r.Get(ctx, "one")
	if err != nil || len(session.Entries) != 2 || session.Entries[1].Text != "It works." || session.Entries[0].Role != "user" {
		t.Fatalf("inspection=%+v err=%v", session, err)
	}
	same, err := r.Refresh(ctx, "one", session.Revision)
	if err != nil || same != nil {
		t.Fatalf("unchanged refresh=%+v err=%v", same, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if same, err := r.Refresh(canceled, "one", session.Revision); same != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled refresh with unchanged revision=%+v err=%v", same, err)
	}
	hits, err := r.MatchTranscripts(ctx, []string{"one/agent-1"}, func(e entity.SessionEntry) bool { return e.Text == "It works." })
	if err != nil || len(hits) != 1 || hits[0] != "one/agent-1" {
		t.Fatalf("hits=%v err=%v", hits, err)
	}
}

func TestKimiHistoryDistinguishesAbsenceFromCancellation(t *testing.T) {
	r := NewSessionRepository(filepath.Join(t.TempDir(), "missing"))
	ctx := t.Context()
	if rows, err := r.List(ctx); rows != nil || err != nil {
		t.Fatalf("missing catalog=%+v err=%v", rows, err)
	}
	if _, err := r.Get(ctx, "one"); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("missing inspection err=%v", err)
	}
	matches := func(entity.SessionEntry) bool { return true }
	if hits, err := r.MatchTranscripts(ctx, []string{"one"}, matches); hits != nil || err != nil {
		t.Fatalf("missing search hits=%v err=%v", hits, err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if rows, err := r.List(canceled); rows != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled catalog=%+v err=%v", rows, err)
	}
	if _, err := r.Get(canceled, "one"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled inspection err=%v", err)
	}
	if hits, err := r.MatchTranscripts(canceled, []string{"one"}, matches); hits != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled search hits=%v err=%v", hits, err)
	}
}

func TestKimiHistoryHidesInjectedPromptsFromInspectionTitleAndSearch(t *testing.T) {
	home := t.TempDir()
	put(t, home, "session_index.jsonl", `{"sessionId":"one","sessionDir":"sessions/work/one","workDir":"/projects/app"}`+"\n")
	put(t, home, "sessions/work/one/state.json", `{"title":"<hook_result hook_event=\"UserPromptSubmit\">hidden title</hook_result>Review the patch"}`)
	put(t, home, "sessions/work/one/agents/main/wire.jsonl", `{"type":"context.append_message","message":{"role":"user","origin":{"kind":"injection","variant":"agents_md"},"content":"hidden structured injection"}}
{"type":"context.append_message","message":{"role":"user","content":"<system-reminder>hidden reminder</system-reminder>"}}
{"type":"context.append_message","message":{"role":"user","origin":{"kind":"task","taskId":"bash-demo","status":"completed","notificationId":"task:bash-demo:completed"},"content":[{"type":"text","text":"<notification id=\"task:bash-demo:completed\" category=\"task\" type=\"task.completed\" source_kind=\"background_task\">hidden task result</notification>"}]}}
{"type":"context.append_message","message":{"role":"user","origin":{"kind":"user"},"content":[{"type":"text","text":"<hook_result hook_event=\"UserPromptSubmit\">hidden hook</hook_result>"},{"type":"text","text":"<system-reminder>another reminder</system-reminder>Review the <system-reminder>literal</system-reminder> patch"}]}}
{"type":"context.append_message","message":{"role":"user","origin":{"kind":"user"},"content":"<notification>Example</notification> is part of the patch"}}
{"type":"context.append_message","message":{"role":"assistant","content":"<system-reminder>assistant example</system-reminder>"}}
`)
	r := NewSessionRepository(home)
	ctx := t.Context()
	rows, err := r.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].Title != "Review the patch" {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	session, err := r.Get(ctx, "one")
	if err != nil || len(session.Entries) != 3 || session.Entries[0].Text != "Review the <system-reminder>literal</system-reminder> patch" || session.Entries[1].Text != "<notification>Example</notification> is part of the patch" || session.Entries[2].Text != "<system-reminder>assistant example</system-reminder>" {
		t.Fatalf("entries=%+v err=%v", session.Entries, err)
	}
	hits, err := r.MatchTranscripts(ctx, []string{"one"}, func(e entity.SessionEntry) bool { return strings.Contains(e.Text, "hidden") })
	if err != nil || len(hits) != 0 {
		t.Fatalf("hidden context leaked into search %v, %v", hits, err)
	}
}
