package codex_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/codex"
)

func TestMatchTranscriptsKeepsHitsWhenSomeRolloutsAreUnavailable(t *testing.T) {
	home := t.TempDir()
	plain := header("duplicate", "2026-12-01", "/repos/active")
	writeRollout(t, home, "sessions/rollout-renamed.jsonl", plain)
	writeRollout(t, home, "archived_sessions/rollout-duplicate.jsonl", plain+conversation)
	writeRollout(t, home, "archived_sessions/rollout-hit.jsonl", header("hit", "2026-12-01", "/repos/archive")+conversation+"invalid after match\n")
	writeRollout(t, home, "sessions/rollout-unrequested.jsonl", header("unrequested", "2026-12-01", "/repos/other")+conversation)
	writeRollout(t, home, "sessions/rollout-corrupt.jsonl", header("corrupt", "2026-12-01", "/repos/bad")+"invalid\n")
	writeRollout(t, home, "sessions/rollout-unidentified.jsonl", "invalid header\n")
	repo := codex.NewSessionRepository(home)
	match := func(entry entity.SessionEntry) bool { return strings.Contains(entry.Text, "Found a.go.") }
	got, err := repo.MatchTranscripts(t.Context(), []string{"duplicate", "hit", "corrupt", "unidentified"}, match)
	if err == nil || !slices.Equal(got, []string{"hit"}) {
		t.Fatalf("expected the archived hit, no duplicate/unrequested hit and a partial error; got %v, %v", got, err)
	}
}

func TestMatchTranscriptsUsesValidatedHeadersAndCatalogPrecedence(t *testing.T) {
	home := t.TempDir()
	older := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	for _, file := range []struct {
		path, body string
		modified   time.Time
	}{
		{"sessions/rollout-fresh.jsonl", header("fresh", "2026-12-01", "/repo") + conversation, older},
		{"sessions/rollout-other-name.jsonl", header("fresh", "2026-12-01", "/repo"), newer},
		{"sessions/rollout-a.jsonl", header("tie", "2026-12-01", "/repo") + conversation, older},
		{"sessions/rollout-tie.jsonl", header("tie", "2026-12-01", "/repo"), older},
		{"sessions/rollout-fallback.jsonl", `{"type":"session_meta","payload":{"id":"fallback","cwd":123}}` + "\n", newer},
		{"archived_sessions/rollout-old-name.jsonl", "\n" + `{"type":"session_meta","payload":{"session_id":"fallback"}}` + "\n" + conversation, older},
		{"sessions/rollout-filename-only.jsonl", header("another-id", "2026-12-01", "/repo") + conversation, newer},
	} {
		writeRollout(t, home, file.path, file.body)
		if err := os.Chtimes(filepath.Join(home, file.path), file.modified, file.modified); err != nil {
			t.Fatal(err)
		}
	}
	repo := codex.NewSessionRepository(home)
	got, err := repo.MatchTranscripts(t.Context(), []string{"fresh", "tie", "fallback", "filename-only", "tie"}, func(entry entity.SessionEntry) bool {
		return entry.Text == "Found a.go."
	})
	if !errors.Is(err, ports.ErrSessionNotFound) || !slices.Equal(got, []string{"tie", "fallback", "tie"}) {
		t.Fatalf("expected the lexical tie-break and validated legacy header hits in request order, with a filename-only miss; got %v, %v", got, err)
	}
}

func TestMatchTranscriptsStopsWhenCanceled(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-first.jsonl", header("first", "2026-12-01", "/repos/one")+conversation)
	writeRollout(t, home, "sessions/rollout-second.jsonl", header("second", "2026-12-01", "/repos/two")+conversation)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	visits := 0
	repo := codex.NewSessionRepository(home)
	_, err := repo.MatchTranscripts(ctx, []string{"first", "second"}, func(entity.SessionEntry) bool {
		visits++
		cancel()
		return false
	})
	if !errors.Is(err, context.Canceled) || visits != 1 {
		t.Fatalf("expected cancellation between records, got %v after %d visits", err, visits)
	}
}

func TestMatchTranscriptsIgnoresHousekeepingAndSearchesTypedParts(t *testing.T) {
	home := t.TempDir()
	const injected = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"shared keyword from injected context"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["environments.environment_context | source"]}}}` + "\n"
	const mixed = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"shared keyword from injected context"},{"type":"input_text","text":"actual request"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["environments.environment_context","user.text"]}}}` + "\n"
	const user = `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"shared keyword in my request"}]}}` + "\n"
	writeRollout(t, home, "sessions/rollout-hidden.jsonl", header("hidden", "2026-12-01", "/repo")+injected)
	writeRollout(t, home, "sessions/rollout-mixed.jsonl", header("mixed", "2026-12-01", "/repo")+mixed)
	writeRollout(t, home, "sessions/rollout-user.jsonl", header("user", "2026-12-01", "/repo")+user)

	repo := codex.NewSessionRepository(home)
	for _, tc := range []struct{ id, want string }{{"hidden", ""}, {"mixed", "actual request"}} {
		inspection, err := repo.Get(t.Context(), tc.id)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, entry := range inspection.Entries {
			texts = append(texts, entry.Text)
		}
		if got := strings.Join(texts, "\n"); got != tc.want {
			t.Errorf("inspection of %s: got %q, want %q", tc.id, got, tc.want)
		}
	}
	rows, err := repo.List(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatalf("expected only searchable sessions in the catalog: %+v, %v", rows, err)
	}
	for _, row := range rows {
		if row.Ref.ID == "mixed" && row.Title != "actual request" {
			t.Errorf("injected text would still match through the catalog title: %q", row.Title)
		}
	}
	ids := []string{"hidden", "mixed", "user"}
	for _, tc := range []struct{ query, want string }{
		{"shared keyword", "user"},
		{"actual request", "mixed"},
	} {
		got, err := repo.MatchTranscripts(t.Context(), ids, func(entry entity.SessionEntry) bool {
			return strings.Contains(entry.Text, tc.query)
		})
		if err != nil || !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%q: got %v, %v; want only %q", tc.query, got, err, tc.want)
		}
	}
}

func TestMatchTranscriptsKeepsHitsFromAccessibleDirectories(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-readable.jsonl", header("readable", "2026-12-01", "/repos/ok")+conversation)
	writeRollout(t, home, "archived_sessions/rollout-blocked.jsonl", header("blocked", "2026-12-01", "/repos/blocked")+conversation)
	archive := filepath.Join(home, "archived_sessions")
	if err := os.Chmod(archive, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(archive, 0o700) })
	if _, err := os.ReadDir(archive); !errors.Is(err, fs.ErrPermission) {
		t.Skip("filesystem does not enforce directory permissions for this user")
	}
	repo := codex.NewSessionRepository(home)
	got, err := repo.MatchTranscripts(t.Context(), []string{"readable", "blocked"}, func(entry entity.SessionEntry) bool {
		return strings.Contains(entry.Text, "Found a.go.")
	})
	if !errors.Is(err, fs.ErrPermission) || !slices.Equal(got, []string{"readable"}) {
		t.Fatalf("expected the readable hit and partial permission error, got %v, %v", got, err)
	}
}

func BenchmarkRepositoryMatchTranscripts4096(b *testing.B) {
	home := b.TempDir()
	const count = 4096
	id := func(i int) string { return fmt.Sprintf("01999fd5-5000-7000-8000-%012x", i) }
	for i := range count {
		name := "rollout-2026-11-01T10-00-00-" + id(i) + ".jsonl"
		path := fmt.Sprintf("sessions/2026/11/%02d/%s", i%28+1, name)
		if i%10 == 0 {
			path = "archived_sessions/" + name
		}
		writeRollout(b, home, path, header(id(i), "2026-11-01", "/bench")+conversation)
	}
	repo := codex.NewSessionRepository(home)
	ids := []string{id(count - 1), id(count / 2), id(0)}
	match := func(entry entity.SessionEntry) bool { return entry.Text == "Found a.go." }
	b.ReportAllocs()
	for b.Loop() {
		if hits, err := repo.MatchTranscripts(b.Context(), ids, match); err != nil || !slices.Equal(hits, ids) {
			b.Fatalf("search = %v, %v; want %v", hits, err, ids)
		}
	}
}
