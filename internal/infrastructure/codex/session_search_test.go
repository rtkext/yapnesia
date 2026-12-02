package codex_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ass/internal/domain/entity"
	"ass/internal/infrastructure/codex"
)

func TestMatchTranscriptsKeepsHitsWhenSomeRolloutsAreUnavailable(t *testing.T) {
	home := t.TempDir()
	plain := header("duplicate", "2026-12-01", "/repos/active")
	writeRollout(t, home, "sessions/rollout-duplicate.jsonl", plain)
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
