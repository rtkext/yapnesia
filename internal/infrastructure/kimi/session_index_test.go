package kimi

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func readKimiIndexPass[T any](t *testing.T, read func(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[T], error)) []T {
	t.Helper()
	var rows []T
	var cursor entity.SessionIndexCursor
	for page := 0; page < 8; page++ {
		batch, err := read(t.Context(), cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Upserts) > 1 || len(batch.Removed) != 0 ||
			(page == 0 && (len(batch.Upserts) != 0 || !batch.HasMore)) ||
			((len(batch.Upserts) != 0 || batch.HasMore) && batch.NextCursor == cursor) {
			t.Fatalf("page %d skipped a candidate, inferred a deletion or did not advance: %+v", page, batch)
		}
		rows = append(rows, batch.Upserts...)
		cursor = batch.NextCursor
		if !batch.HasMore {
			return rows
		}
	}
	t.Fatal("index pass did not finish")
	return nil
}

func TestKimiIndexReadsBoundedNormalizedProjections(t *testing.T) {
	home := t.TempDir()
	put(t, home, "session_index.jsonl", strings.Repeat(" ", 4096)+`{"sessionId":"one","sessionDir":"sessions/work/one","workDir":"/project"}
{"sessionId":"unsafe","sessionDir":"../outside/unsafe"}
`)
	put(t, home, "sessions/work/one/agents/main/wire.jsonl", `{"type":"context.append_message","message":{"role":"user","origin":{"kind":"injection"},"content":"hidden"}}
{"type":"context.append_message","message":{"role":"user","content":"<system-reminder>hidden</system-reminder>Review the patch"}}
{"type":"usage.record","time":1795900000000,"agentId":"main","usageScope":"turn","model":"kimi","usage":{"inputOther":100,"inputCacheRead":800,"inputCacheCreation":30,"output":20}}
{"type":"usage.record","time":1795900001000,"agentId":"main","usageScope":"session","model":"kimi","usage":{"inputOther":500}}
{"type":"usage.record","time":1795900002000,"agentId":"agent-1","usageScope":"turn","model":"child","usage":{"inputOther":600}}
`)
	put(t, home, "sessions/work/one/agents/agent-1/wire.jsonl", `{"type":"context.append_loop_event","event":{"type":"content.part","stepUuid":"s","part":{"type":"text","text":"Step "}}}
{"type":"context.append_loop_event","event":{"type":"content.part","stepUuid":"s","part":{"type":"text","text":"result"}}}
{"type":"usage.record","time":1795900003000,"agentId":"agent-1","usageScope":"turn","model":"child","usage":{"inputOther":20,"output":5}}
`)

	r := NewSessionRepository(home)
	catalog, hasCatalog := any(r).(ports.SessionCatalogIndexSource)
	transcripts, hasTranscripts := any(r).(ports.SessionTranscriptIndexSource)
	usage, hasUsage := any(r).(ports.SessionTokenUsageIndexSource)
	if !hasCatalog || !hasTranscripts || !hasUsage {
		t.Fatal("Kimi does not supply all three index source ports")
	}
	catalogRows := readKimiIndexPass(t, catalog.ReadCatalogBatch)
	transcriptRows := readKimiIndexPass(t, transcripts.ReadTranscriptBatch)
	usageRows := readKimiIndexPass(t, usage.ReadTokenUsageBatch)
	if len(catalogRows) != 2 || len(transcriptRows) != 2 || len(usageRows) != 2 {
		t.Fatalf("want two agent projections per stream: %v %v %v", catalogRows, transcriptRows, usageRows)
	}
	directCatalog, err := r.List(t.Context())
	if err != nil || len(directCatalog) != 2 {
		t.Fatalf("direct catalog = %+v, %v", directCatalog, err)
	}
	wantCatalog := map[string]entity.SessionMetadata{}
	for _, meta := range directCatalog {
		wantCatalog[meta.Ref.ID] = meta
	}
	for _, row := range catalogRows {
		if row.Locator == "" || row.Revision == "" || !reflect.DeepEqual(row.Metadata, wantCatalog[row.Metadata.Ref.ID]) {
			t.Fatalf("catalog projection = %+v, direct metadata = %+v", row, wantCatalog[row.Metadata.Ref.ID])
		}
		delete(wantCatalog, row.Metadata.Ref.ID)
	}
	for _, row := range transcriptRows {
		direct, err := r.Get(t.Context(), row.Ref.ID)
		if err != nil || row.Revision != direct.Revision || !reflect.DeepEqual(row.Entries, direct.Entries) {
			t.Fatalf("transcript projection = %+v, direct inspection = %+v, %v", row, direct, err)
		}
	}
	wantEvents := map[string]entity.TokenUsageEvent{
		"one":         {At: time.UnixMilli(1795900000000), Project: "/project", Model: "kimi", Usage: entity.TokenUsage{Total: 950, CacheableInput: 930, CachedInput: 800}},
		"one/agent-1": {At: time.UnixMilli(1795900003000), Project: "/project", Model: "child", Usage: entity.TokenUsage{Total: 25}},
	}
	totals := entity.TokenUsageTotals{}
	for _, row := range usageRows {
		if row.Revision == "" || len(row.Events) != 1 || row.Events[0] != wantEvents[row.Ref.ID] {
			t.Fatalf("usage projection = %+v, want %+v", row, wantEvents[row.Ref.ID])
		}
		event := row.Events[0]
		totals.Add(entity.TokenUsageKey{Agent: row.Ref.Source, Model: event.Model, Project: event.Project}, event.Usage)
		delete(wantEvents, row.Ref.ID)
	}
	direct, err := r.ReadTokenUsage(t.Context(), time.UnixMilli(1795900000000), time.UnixMilli(1795900003000))
	if err != nil || !maps.Equal(totals, direct) {
		t.Fatalf("usage projection = %v, direct totals = %v, %v", totals, direct, err)
	}
}

func TestKimiIndexResumesAppendedJournalAndRetriesPartialTail(t *testing.T) {
	home := t.TempDir()
	row := func(id string) string {
		put(t, home, "sessions/work/"+id+"/agents/main/wire.jsonl", `{"type":"context.append_message","message":{"role":"user","content":"Review"}}`+"\n")
		return "{\"sessionId\":\"" + id + "\",\"sessionDir\":\"sessions/work/" + id + "\"}\n"
	}
	first, second, third := row("first"), row("second"), row("third")
	journal := "session_index.jsonl"
	partial := third[:len(third)/2]
	put(t, home, journal, first+second)
	r := NewSessionRepository(home)
	catalog, ok := any(r).(ports.SessionCatalogIndexSource)
	if !ok {
		t.Fatal("Kimi does not supply the catalog index source")
	}
	var cursor entity.SessionIndexCursor
	read := func(wantID string, wantMore bool) {
		t.Helper()
		batch, err := catalog.ReadCatalogBatch(t.Context(), cursor, 1)
		id := ""
		if len(batch.Upserts) == 1 {
			id = batch.Upserts[0].Metadata.Ref.ID
		}
		if err != nil || id != wantID || len(batch.Upserts) > 1 || len(batch.Removed) != 0 ||
			batch.HasMore != wantMore || (wantMore && batch.NextCursor == cursor) {
			t.Fatalf("page = %+v, %v; want ID %q and more %v", batch, err, wantID, wantMore)
		}
		cursor = batch.NextCursor
	}
	read("second", true)
	put(t, home, journal, first+second+partial)
	read("first", false)

	// A pass ignores appends beyond its opening snapshot, even if they
	// complete a partial record it already skipped.
	read("", true)
	put(t, home, journal, first+second+third)
	read("second", true)
	read("first", false)
	read("third", true)
	read("second", true)
	read("first", false)

	read("third", true)
	if err := os.Rename(filepath.Join(home, journal), filepath.Join(home, journal+".away")); err != nil {
		t.Fatal(err)
	}
	read("", false)
	if err := os.Rename(filepath.Join(home, journal+".away"), filepath.Join(home, journal)); err != nil {
		t.Fatal(err)
	}

	// A smaller replacement restarts an unfinished pass without claiming removals.
	read("third", true)
	put(t, home, journal+".new", row("replacement"))
	if err := os.Rename(filepath.Join(home, journal+".new"), filepath.Join(home, journal)); err != nil {
		t.Fatal(err)
	}
	read("replacement", false)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := catalog.ReadCatalogBatch(ctx, cursor, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read = %v", err)
	}
}

func TestKimiIndexNewestNativeRowOwnsAllParentAgents(t *testing.T) {
	home := t.TempDir()
	put(t, home, "session_index.jsonl", `{"sessionId":"moved","sessionDir":"sessions/old/moved"}
{"sessionId":"missing","sessionDir":"sessions/old/missing"}
{"sessionId":"moved","sessionDir":"sessions/new/moved"}
{"sessionId":"missing","sessionDir":"sessions/new/missing"}
{"sessionId":"moved","sessionDir":"../outside/moved"}
`)
	const wire = `{"type":"context.append_message","message":{"role":"user","content":"Review"}}
`
	put(t, home, "sessions/old/moved/agents/main/wire.jsonl", wire)
	put(t, home, "sessions/old/moved/agents/agent-1/wire.jsonl", wire)
	put(t, home, "sessions/old/missing/agents/main/wire.jsonl", wire)
	put(t, home, "sessions/new/moved/agents/main/wire.jsonl", wire)
	put(t, home, "sessions/new/moved/agents/agent-2/wire.jsonl", wire)
	// Reopen on every page: parent ownership must live in the opaque checkpoint.
	rows := readKimiIndexPass(t, func(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
		return NewSessionRepository(home).ReadCatalogBatch(ctx, cursor, limit)
	})
	got := map[string]string{}
	for _, row := range rows {
		got[row.Metadata.Ref.ID] = row.Locator
	}
	want := map[string]string{
		"moved":         "sessions/new/moved/agents/main/wire.jsonl",
		"moved/agent-2": "sessions/new/moved/agents/agent-2/wire.jsonl",
	}
	if len(rows) != len(want) || !maps.Equal(got, want) {
		t.Fatalf("indexed journal occurrences = %+v, want only current wires %+v", rows, want)
	}
}
