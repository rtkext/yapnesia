package codex_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/codex"

	"github.com/klauspost/compress/zstd"
)

func TestIndexCatalogChangesRevisionWhenOnlySavedTitleChanges(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-main.jsonl", header("main", "2026-12-03", "/work")+conversation)
	writeRollout(t, home, "session_index.jsonl", `{"id":"main","thread_name":"Original"}`+"\n")
	repo := codex.NewSessionRepository(home)
	read := func() entity.IndexedSession {
		t.Helper()
		batch, err := repo.ReadCatalogBatch(t.Context(), "", 1)
		if err != nil || len(batch.Upserts) != 1 {
			t.Fatalf("read catalog page: %+v, %v", batch, err)
		}
		return batch.Upserts[0]
	}
	first := read()
	writeRollout(t, home, "session_index.jsonl", `{"id":"main","thread_name":"Renamed externally"}`+"\n")
	second := read()
	if first.Metadata.Title != "Original" || second.Metadata.Title != "Renamed externally" || first.Revision == second.Revision {
		t.Fatalf("catalog revision did not track the separately stored title: %+v -> %+v", first, second)
	}
}

func TestIndexCatalogWithdrawsSupersededVisibleDuplicate(t *testing.T) {
	home := t.TempDir()
	const visible = "sessions/rollout-z.jsonl"
	const housekeeping = "sessions/rollout-a.jsonl"
	writeRollout(t, home, visible, header("duplicate", "2026-12-03", "/work")+conversation)
	writeRollout(t, home, housekeeping, header("duplicate", "2026-12-03", "/work"))
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(home, visible), at, at); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(home, housekeeping), at, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	r := codex.NewSessionRepository(home)
	first, err := r.ReadCatalogBatch(t.Context(), "", 1)
	if err != nil || len(first.Upserts) != 1 {
		t.Fatalf("first candidate = %+v, %v", first, err)
	}
	second, err := codex.NewSessionRepository(home).ReadCatalogBatch(t.Context(), first.NextCursor, 1)
	if err != nil || len(second.Upserts) != 0 || !reflect.DeepEqual(second.Removed, []entity.SessionRef{first.Upserts[0].Metadata.Ref}) {
		t.Fatalf("preferred housekeeping rollout must withdraw earlier visible copy: %+v, %v", second, err)
	}
	if rows, err := r.List(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("direct catalog = %+v, %v", rows, err)
	}
}

func TestIndexCatalogResumesNewestFirstAndKeepsTheActiveCopy(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/2025/12/31/rollout-old.jsonl", header("old", "2025-12-31", "/old")+conversation)
	writeRollout(t, home, "sessions/2026/12/02/rollout-new.jsonl", header("new", "2026-12-02", "/live")+conversation)
	writeRollout(t, home, "sessions/2026/12/03/rollout-empty.jsonl", "")
	// A full catalog read would fail before returning the first page.
	writeRollout(t, home, "archived_sessions/rollout-duplicate.jsonl", "not a rollout\n")
	writeRollout(t, home, "session_index.jsonl", `{"id":"new","thread_name":"Named live"}`+"\n")

	var source ports.SessionCatalogIndexSource = codex.NewSessionRepository(home)
	first, err := source.ReadCatalogBatch(t.Context(), "", 1)
	if err != nil || len(first.Upserts) != 0 || !first.HasMore || first.NextCursor == "" || len(first.Removed) != 0 {
		t.Fatalf("empty rollout should consume the batch and advance: %+v, %v", first, err)
	}
	writeRollout(t, home, "archived_sessions/rollout-duplicate.jsonl", header("new", "2026-12-02", "/archive")+conversation)
	scope := source.IndexScope()
	if scope.Source != entity.SessionSourceCodex || scope.StoreID == "" || scope != codex.NewSessionRepository(home).IndexScope() {
		t.Fatalf("inconsistent Codex scope: %+v", scope)
	}
	other := codex.NewSessionRepository(filepath.Join(home, "other"))
	if other.IndexScope() == scope {
		t.Fatal("separate configured stores have the same scope")
	}
	if _, err := other.ReadCatalogBatch(t.Context(), first.NextCursor, 1); err == nil {
		t.Fatal("accepted a checkpoint from another store")
	}
	if _, err := source.ReadCatalogBatch(t.Context(), first.NextCursor, 0); err == nil {
		t.Fatal("accepted a nonpositive limit")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := source.ReadCatalogBatch(ctx, first.NextCursor, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled catalog read: %v", err)
	}

	// Restart the adapter between pages; the checkpoint carries the traversal.
	rows, done := readIndexPass(t, first.NextCursor, func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
		return codex.NewSessionRepository(home).ReadCatalogBatch(t.Context(), cursor, limit)
	})
	listed, err := codex.NewSessionRepository(home).List(t.Context())
	if err != nil || len(rows) != 2 || len(listed) != 2 || rows[0].Metadata != listed[0] || rows[1].Metadata != listed[1] ||
		rows[0].Metadata.CWD != "/live" || rows[0].Metadata.Title != "Named live" || rows[0].Locator == "" || rows[0].Revision == "" {
		t.Fatalf("paged catalog = %+v, direct catalog = %+v, %v", rows, listed, err)
	}

	writeRollout(t, home, "sessions/2026/12/04/rollout-added.jsonl", header("added", "2026-12-04", "/added")+conversation)
	next, err := source.ReadCatalogBatch(t.Context(), done, 1)
	if err != nil || len(next.Upserts) != 1 || next.Upserts[0].Metadata.Ref.ID != "added" || next.NextCursor == done {
		t.Fatalf("completed checkpoint should start another bounded pass: %+v, %v", next, err)
	}
}

func TestIndexCatalogKeepsMetadataOnlyAncestorsWithoutPublishingOtherHousekeeping(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-root.jsonl", header("root", "2026-12-02", "/root"))
	writeRollout(t, home, "sessions/rollout-other.jsonl", header("other", "2026-12-02", "/other"))
	writeRollout(t, home, "sessions/rollout-middle.jsonl", `{"type":"session_meta","payload":{"id":"middle","source":"subagent","parent_thread_id":"root"}}`+"\n")
	writeRollout(t, home, "sessions/rollout-child.jsonl", `{"type":"session_meta","payload":{"id":"child","source":"subagent","parent_thread_id":"middle"}}`+"\n"+conversation)
	source := codex.NewSessionRepository(home)
	rows, _ := readIndexPass(t, "", func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
		return source.ReadCatalogBatch(t.Context(), cursor, limit)
	})
	want := map[string]string{"child": "middle", "middle": "root", "root": ""}
	got := make(map[string]string)
	for _, row := range rows {
		got[row.Metadata.Ref.ID] = row.Metadata.ParentRef.ID
		if row.Metadata.IsSubagent != (row.Metadata.ParentRef.ID != "") {
			t.Fatalf("wrong subagent flag: %+v", row.Metadata)
		}
	}
	if !maps.Equal(got, want) || len(rows) != len(want) {
		t.Fatalf("indexed ancestry = %v; want %v", got, want)
	}
}

func TestIndexTranscriptMatchesInspectionAndUpdatesAfterArchiveMove(t *testing.T) {
	home := t.TempDir()
	active := "sessions/rollout-active.jsonl"
	archive := "archived_sessions/rollout-copy.jsonl"
	writeRollout(t, home, active, header("one", "2026-12-02", "/active")+conversation+`{"type":"response_`)
	writeRollout(t, home, archive, header("one", "2026-12-02", "/archive")+conversation+
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Archived."}]}}`+"\n")
	repo := codex.NewSessionRepository(home)
	var source ports.SessionTranscriptIndexSource = repo
	rows, done := readIndexPass(t, "", func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
		return source.ReadTranscriptBatch(t.Context(), cursor, limit)
	})
	detail, err := repo.Get(t.Context(), "one")
	if err != nil || len(rows) != 1 || rows[0].Ref != detail.Metadata.Ref || rows[0].Revision != detail.Revision ||
		!reflect.DeepEqual(rows[0].Entries, detail.Entries) || len(rows[0].Entries) != 4 {
		t.Fatalf("transcript projection = %+v; inspection = %+v, %v", rows, detail, err)
	}

	if err := os.Remove(filepath.Join(home, active)); err != nil {
		t.Fatal(err)
	}
	next, _ := readIndexPass(t, done, func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
		return source.ReadTranscriptBatch(t.Context(), cursor, limit)
	})
	if len(next) != 1 || next[0].Ref != rows[0].Ref || next[0].Revision == rows[0].Revision ||
		len(next[0].Entries) != 5 || next[0].Entries[4].Text != "Archived." {
		t.Fatalf("archived transcript projection = %+v", next)
	}
}

func TestIndexTokenUsageKeepsTimestampedForkDeltasAcrossPages(t *testing.T) {
	home := t.TempDir()
	const parent = `{"timestamp":"2026-12-01T10:00:00Z","type":"session_meta","payload":{"id":"parent","cwd":"/parent","model":"base"}}` + "\n"
	const copiedTurn = `{"type":"turn_context","payload":{"turn_id":"parent-turn","model":"base"}}` + "\n"
	const counters = `"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100,"input_tokens":80,"cached_input_tokens":50},"last_token_usage":{"total_tokens":100}}}}` + "\n"
	writeRollout(t, home, "sessions/2026/12/03/rollout-first-child.jsonl",
		`{"timestamp":"2026-12-02T10:00:00Z","type":"session_meta","payload":{"id":"child","forked_from_id":"parent"}}`+"\n"+parent+copiedTurn+
			`{"timestamp":"2026-12-02T10:01:00Z",`+counters+
			`{"type":"turn_context","payload":{"turn_id":"child-turn","cwd":"/child","model":"child"}}`+"\n"+
			`{"timestamp":"2026-12-02T10:02:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":125,"input_tokens":100,"cached_input_tokens":60},"last_token_usage":{"total_tokens":25}}}}`+"\n"+
			`{"timestamp":"2026-12-02T10:03:00Z","type":"token_usage_record","payload":{"thread_id":"child","response_id":"new","usage":{"total_tokens":15,"input_tokens":10,"cached_input_tokens":3}}}`+"\n")
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	writeRollout(t, home, "archived_sessions/rollout-parent.jsonl.zst",
		string(encoder.EncodeAll([]byte(parent+copiedTurn+`{"timestamp":"2026-12-01T10:01:00Z",`+counters), nil)))
	writeRollout(t, home, "archived_sessions/rollout-empty.jsonl", header("empty", "2026-12-01", "/empty"))
	rows, _ := readIndexPass(t, "", func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
		var source ports.SessionTokenUsageIndexSource = codex.NewSessionRepository(home)
		return source.ReadTokenUsageBatch(t.Context(), cursor, limit)
	})
	if len(rows) != 3 {
		t.Fatalf("usage rows = %+v", rows)
	}
	at := func(day, min int) time.Time { return time.Date(2026, 12, day, 10, min, 0, 0, time.UTC) }
	want := map[string][]entity.TokenUsageEvent{
		"empty":  nil, // A valid session with no usage is a complete empty snapshot.
		"parent": {{At: at(1, 1), Model: "base", Project: "/parent", Usage: entity.TokenUsage{Total: 100, CacheableInput: 80, CachedInput: 50}}},
		"child": {
			{At: at(2, 2), Model: "child", Project: "/child", Usage: entity.TokenUsage{Total: 25, CacheableInput: 20, CachedInput: 10}},
			{At: at(2, 3), Model: "child", Project: "/child", Usage: entity.TokenUsage{Total: 15, CacheableInput: 10, CachedInput: 3}},
		},
	}
	totals := make(entity.TokenUsageTotals)
	for _, row := range rows {
		expected, ok := want[row.Ref.ID]
		if !ok || row.Revision == "" || !reflect.DeepEqual(row.Events, expected) {
			t.Fatalf("%s usage events = %+v; want %+v", row.Ref.ID, row.Events, want[row.Ref.ID])
		}
		for _, event := range row.Events {
			totals.Add(entity.TokenUsageKey{Agent: row.Ref.Source, Model: event.Model, Project: event.Project}, event.Usage)
		}
	}
	direct, err := codex.NewSessionRepository(home).ReadTokenUsage(t.Context(), time.Time{}, at(3, 0))
	if err != nil || !maps.Equal(totals, direct) {
		t.Fatalf("indexed usage = %+v; direct usage = %+v, %v", totals, direct, err)
	}
}

func TestIndexTokenUsageOmitsUnresolvedCopiedForkInsteadOfReplacingItsSnapshot(t *testing.T) {
	home := t.TempDir()
	writeRollout(t, home, "sessions/rollout-child.jsonl", `{"type":"session_meta","payload":{"id":"child","forked_from_id":"missing"}}
{"type":"session_meta","payload":{"id":"missing"}}
{"timestamp":"2026-12-02T10:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100},"last_token_usage":{"total_tokens":100}}}}
{"timestamp":"2026-12-02T10:02:00Z","type":"token_usage_record","payload":{"thread_id":"child","response_id":"owned","usage":{"total_tokens":10}}}
`)
	read := codex.NewSessionRepository(home).ReadTokenUsageBatch
	rows, _ := readIndexPass(t, "", func(cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
		return read(t.Context(), cursor, limit)
	})
	if len(rows) != 0 {
		t.Fatalf("fork with an unknown inherited prefix replaced its snapshot: %+v", rows)
	}
}

func readIndexPass[T any](t *testing.T, cursor entity.SessionIndexCursor, read func(entity.SessionIndexCursor, int) (entity.SessionIndexBatch[T], error)) ([]T, entity.SessionIndexCursor) {
	t.Helper()
	var rows []T
	for range 20 {
		batch, err := read(cursor, 1)
		if err != nil || len(batch.Upserts) > 1 || len(batch.Removed) != 0 || batch.NextCursor == cursor {
			t.Fatalf("limit-one batch = %+v, %v", batch, err)
		}
		rows = append(rows, batch.Upserts...)
		cursor = batch.NextCursor
		if !batch.HasMore {
			return rows, cursor
		}
	}
	t.Fatal("bounded pass did not finish")
	return nil, ""
}
