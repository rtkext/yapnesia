package codex

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"

	"github.com/klauspost/compress/zstd"
)

func TestReadTokenUsageCountsDeltasOnceInTheirTurnAndPeriod(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	record := func(hours, input, cached, output int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":4,"total_tokens":%d}}}}`+"\n",
			now.Add(time.Duration(hours)*time.Hour).Format(time.RFC3339), input, cached, output, input+output)
	}
	first := `{"type":"session_meta","payload":{"id":"s","cwd":"/work/services"}}` + "\n" +
		`{"type":"turn_context","payload":{"model":"first"}}` + "\n" +
		record(-48, 80, 60, 20) + record(-2, 200, 150, 40) + record(-1, 200, 150, 40)
	switchModel := `{"type":"turn_context","payload":{"model":"second","cwd":"/work/cluster"}}` + "\n"
	for dir, log := range map[string]string{
		"sessions":          first + switchModel + record(0, 250, 190, 60) + record(1, 550, 490, 60),
		"archived_sessions": first,
	} {
		path := filepath.Join(home, dir, "rollout-s.jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(log), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-72*time.Hour), now.Add(-72*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := NewSessionRepository(home).ReadTokenUsage(t.Context(), now.Add(-24*time.Hour), now)
	want := entity.TokenUsageTotals{
		{Agent: entity.SessionSourceCodex, Model: "first", Project: "/work/services"}: {Total: 140, CacheableInput: 120, CachedInput: 90},
		{Agent: entity.SessionSourceCodex, Model: "second", Project: "/work/cluster"}: {Total: 70, CacheableInput: 50, CachedInput: 40},
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("usage = %+v, %v; want %+v", got, err, want)
	}
}

func TestReadTokenUsageContinuesAfterOversizedTranscriptRecord(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	count := func(n int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d}}}}`+"\n", now.Format(time.RFC3339), n)
	}
	body := `{"type":"session_meta","payload":{"id":"s","model":"gpt"}}` + "\n" + count(10) +
		`{"type":"response_item","payload":{"text":"` + strings.Repeat("x", 16<<20) + `"}}` + "\n" + count(25)
	if err := os.WriteFile(filepath.Join(dir, "rollout-s.jsonl"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := NewSessionRepository(home).ReadTokenUsage(t.Context(), now.Add(-time.Hour), now)
	if got := rows[entity.TokenUsageKey{Agent: entity.SessionSourceCodex, Model: "gpt"}].Total; got != 25 || !errors.Is(err, sessionfiles.ErrLineTooLong) {
		t.Fatalf("want 25 tokens with an incomplete-data warning, got %d and %v", got, err)
	}
}

func TestReadTokenUsageDoesNotCountCopiedForkHistory(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	count := func(at time.Time, total, last int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"total_tokens":%d}}}}`+"\n", at.Format(time.RFC3339), total, last)
	}
	turn := `{"type":"turn_context","payload":{"turn_id":"parent-turn","model":"parent"}}` + "\n"
	parent := `{"type":"session_meta","payload":{"id":"parent","model":"parent"}}` + "\n"
	child := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"child","forked_from_id":"parent"}}`+"\n", now.Add(-time.Hour).Format(time.RFC3339))
	for id, body := range map[string]string{
		"parent": parent + turn + count(now.Add(-48*time.Hour), 300, 300),
		"child": child + parent + turn + count(now.Add(-time.Hour), 300, 300) +
			`{"type":"turn_context","payload":{"turn_id":"child-turn","model":"child"}}` + "\n" + count(now, 370, 70) +
			`{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"child"}}` + "\n" + count(now, 380, 10),
	} {
		if err := os.WriteFile(filepath.Join(dir, "rollout-"+id+".jsonl"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := NewSessionRepository(home).ReadTokenUsage(t.Context(), now.Add(-24*time.Hour), now)
	want := entity.TokenUsageTotals{{Agent: entity.SessionSourceCodex, Model: "child"}: {Total: 80}}
	if err != nil || !maps.Equal(rows, want) {
		t.Fatalf("fork usage = %+v, %v; want %+v", rows, err, want)
	}
}

func TestReadTokenUsageCountsDurableResponsesWithoutCountingPairedSnapshots(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	at := now.Format(time.RFC3339)
	snapshot := func(tokens int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d}}}}`+"\n", at, tokens)
	}
	response := func(thread, id string, tokens int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"token_usage_record","payload":{"thread_id":%q,"response_id":%q,"usage":{"input_tokens":20,"cached_input_tokens":10,"total_tokens":%d}}}`+"\n",
			at, thread, id, tokens)
	}
	body := `{"type":"session_meta","payload":{"id":"s","model":"gpt"}}` + "\n" +
		snapshot(100) + response("parent", "copied", 500) + response("s", "first", 30) + snapshot(130) +
		response("s", "compaction", 25) + response("s", "compaction", 25) +
		response("s", "next", 40) + snapshot(170)
	if err := os.WriteFile(filepath.Join(dir, "rollout-s.jsonl"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := NewSessionRepository(home).ReadTokenUsage(t.Context(), now.Add(-time.Hour), now)
	want := entity.TokenUsage{Total: 195, CacheableInput: 60, CachedInput: 30}
	if got := rows[entity.TokenUsageKey{Agent: entity.SessionSourceCodex, Model: "gpt"}]; got != want || err != nil {
		t.Fatalf("durable usage = %+v, %v; want %+v", got, err, want)
	}
}

func TestReadTokenUsageIncludesCompressedRollouts(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	count := func(at time.Time, input, cached int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d,"input_tokens":%d,"cached_input_tokens":%d}}}}`+"\n",
			at.Format(time.RFC3339), input+10, input, cached)
	}
	write := func(path string, data []byte) {
		t.Helper()
		path = filepath.Join(home, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()

	live := `{"type":"session_meta","payload":{"id":"live","cwd":"/work/live","model":"new"}}` + "\n" + count(now, 60, 30)
	archive := `{"type":"session_meta","payload":{"id":"archive","cwd":"/work/archive","model":"old"}}` + "\n" +
		count(now.Add(-48*time.Hour), 30, 20) + count(now, 90, 60)
	write("sessions/rollout-live.jsonl", []byte(live))
	write("sessions/rollout-live.jsonl.zst", []byte("unreadable duplicate representation"))
	write("archived_sessions/rollout-copy.jsonl.zst", encoder.EncodeAll([]byte(live), nil))
	write("archived_sessions/rollout-archive.jsonl.zst", encoder.EncodeAll([]byte(archive), nil))
	want := entity.TokenUsageTotals{
		{Agent: entity.SessionSourceCodex, Model: "new", Project: "/work/live"}:    {Total: 70, CacheableInput: 60, CachedInput: 30},
		{Agent: entity.SessionSourceCodex, Model: "old", Project: "/work/archive"}: {Total: 60, CacheableInput: 60, CachedInput: 40},
	}

	repo := NewSessionRepository(home)
	since := now.Add(-24 * time.Hour)
	got, err := repo.ReadTokenUsage(t.Context(), since, now)
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("mixed rollout usage = %+v, %v; want %+v", got, err, want)
	}

	write("archived_sessions/rollout-broken.jsonl.zst", []byte("invalid zstd stream"))
	got, err = repo.ReadTokenUsage(t.Context(), since, now)
	if err == nil || !strings.Contains(err.Error(), "rollout-broken.jsonl.zst") || !maps.Equal(got, want) {
		t.Fatalf("broken archive should report incomplete data and keep valid counts: %+v, %v", got, err)
	}
}
