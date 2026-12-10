package opencode

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type openCodeIndexSource interface {
	ports.SessionCatalogIndexSource
	ports.SessionTranscriptIndexSource
	ports.SessionTokenUsageIndexSource
}

func openCodeIndex(t *testing.T, r *SessionRepository) openCodeIndexSource {
	t.Helper()
	source, ok := any(r).(openCodeIndexSource)
	if !ok {
		t.Fatal("OpenCode does not implement the three index sources")
	}
	return source
}

func TestSQLiteIndexResumesPastAnEmptyCatalogCandidate(t *testing.T) {
	for _, schema := range []string{"v1", "v2-inline", "v2-split"} {
		t.Run(schema, func(t *testing.T) {
			ctx := t.Context()
			var r *SessionRepository
			var db *sql.DB
			table, child, main := "session_v2", "child", "main"
			if schema == "v1" {
				db, r = v1RepositoryFixture(t)
				table, child, main = "session", "ses_child", "ses_main"
			} else {
				var path string
				db, path = fixture(t, schema == "v2-split")
				r = NewSessionRepository(path)
			}
			source := openCodeIndex(t, r)
			execute(t, db, "INSERT INTO "+table+"(id,directory,title,time_created,time_updated) VALUES ('zzz','/work','Ancestor',1,1)")
			execute(t, db, "UPDATE "+table+" SET parent_id='zzz' WHERE id=?", main)
			want, err := r.List(ctx)
			if err != nil || len(want) != 3 || want[2].Ref.ID != "zzz" {
				t.Fatalf("direct catalog lost the hidden ancestor: %+v, %v", want, err)
			}
			first, err := source.ReadCatalogBatch(ctx, "", 1)
			if err != nil || len(first.Upserts) != 1 || first.Upserts[0].Metadata != want[0] || !first.HasMore || first.NextCursor == "" {
				t.Fatalf("first page = %+v, %v", first, err)
			}
			// Inserting a preceding key must not move this cursor backwards.
			execute(t, db, "INSERT INTO "+table+"(id,directory,title,time_created,time_updated) VALUES ('aaa','/work','New',1,1)")
			second, err := source.ReadCatalogBatch(ctx, first.NextCursor, 1)
			if err != nil || len(second.Upserts) != 0 || !second.HasMore || second.NextCursor == first.NextCursor || len(second.Removed) != 0 {
				t.Fatalf("empty page = %+v, %v", second, err)
			}
			third, err := source.ReadCatalogBatch(ctx, second.NextCursor, 1)
			if err != nil || len(third.Upserts) != 1 || third.Upserts[0].Metadata != want[1] {
				t.Fatalf("third page = %+v, %v", third, err)
			}
			tail, cursor := collectIndexPass(t, source.ReadCatalogBatch, third.NextCursor)
			if !third.HasMore || len(tail) != 1 || tail[0].Metadata != want[2] {
				t.Fatalf("indexed catalog lost the hidden ancestor: %+v", tail)
			}
			execute(t, db, "DELETE FROM "+table+" WHERE id=?", child)
			firstAgain, err := source.ReadCatalogBatch(ctx, cursor, 1)
			if err != nil || !firstAgain.HasMore || len(firstAgain.Upserts) != 0 || len(firstAgain.Removed) != 0 || firstAgain.NextCursor == cursor {
				t.Fatalf("new pass = %+v, %v", firstAgain, err)
			}

			view, err := r.Get(ctx, main)
			if err != nil {
				t.Fatal(err)
			}
			assertMain := func(rows []entity.IndexedTranscript) entity.IndexedTranscript {
				t.Helper()
				for _, row := range rows {
					if row.Ref.ID == main {
						return row
					}
				}
				t.Fatalf("missing transcript %q: %+v", main, rows)
				return entity.IndexedTranscript{}
			}
			transcript, finished := collectIndexPass(t, source.ReadTranscriptBatch, "")
			indexed := assertMain(transcript)
			if !slices.Equal(indexed.Entries, view.Entries) || indexed.Revision != view.Revision {
				t.Fatalf("indexed transcript differs from inspection: %+v vs %+v", indexed, view)
			}
			switch schema {
			case "v1":
				execute(t, db, "UPDATE part SET data=?,time_updated=10001 WHERE id='prt_5'", `{"type":"text","text":"Updated"}`)
			case "v2-inline":
				execute(t, db, "UPDATE session_message SET data=?,time_updated=time_updated+1 WHERE id='assistant'", `{"content":[{"type":"text","text":"Updated"}]}`)
			case "v2-split":
				execute(t, db, "UPDATE session_part SET data=?,time_updated=time_updated+1 WHERE message_id='assistant' AND ordinal=0", `{"text":"Updated"}`)
			}
			changed, _ := collectIndexPass(t, source.ReadTranscriptBatch, finished)
			row := assertMain(changed)
			if row.Revision == indexed.Revision || len(row.Entries) < 2 || row.Entries[1].Text != "Updated" {
				t.Fatalf("next transcript pass missed a part-only update: %+v", row)
			}
		})
	}
}

func TestOpenCodeIndexUsagePreservesRealContributions(t *testing.T) {
	for _, schema := range []string{"v1", "v2", "legacy"} {
		t.Run(schema, func(t *testing.T) {
			var r *SessionRepository
			wantAt := millis(125)
			wantUsage := entity.TokenUsage{Total: 7, CacheableInput: 5, CachedInput: 4}
			payload := `{"input":1,"output":2,"cache":{"read":4,"write":0}}`
			switch schema {
			case "v1":
				var db *sql.DB
				db, r = v1RepositoryFixture(t)
				execute(t, db, `INSERT INTO session VALUES ('fork',NULL,'/work/index','',110,130)`)
				execute(t, db, `INSERT INTO message VALUES ('copied','fork',105,125,'{"role":"assistant","time":{"completed":125},"tokens":{"output":80}}')`)
				execute(t, db, `INSERT INTO message VALUES ('fresh','fork',120,125,'{"role":"assistant","providerID":"p","modelID":"m","time":{"completed":130},"tokens":{"output":80}}')`)
				execute(t, db, `INSERT INTO part VALUES ('step','fresh','fork',125,125,?)`, fmt.Sprintf(`{"type":"step-finish","tokens":%s}`, payload))
			case "v2":
				db, path := fixture(t, true)
				r = NewSessionRepository(path)
				execute(t, db, `INSERT INTO session_v2 VALUES ('fork',NULL,'/work/index','',NULL,110,130,'removed')`)
				execute(t, db, `INSERT INTO session_message VALUES ('copied_1','fork','assistant',1,120,125,'{"time":{"completed":125},"tokens":{"output":80}}')`)
				execute(t, db, `INSERT INTO session_message VALUES ('compacted','fork','compaction',2,125,125,?)`,
					fmt.Sprintf(`{"model":{"providerID":"p","id":"m"},"tokens":%s}`, payload))
			case "legacy":
				r = &SessionRepository{legacyRoot: t.TempDir()}
				for path, data := range map[string]string{
					"session/proj/fork.json":   `{"id":"fork","projectID":"proj","directory":"/work/index","time":{"created":110,"updated":130}}`,
					"message/fork/copied.json": `{"id":"copied","sessionID":"fork","role":"assistant","time":{"created":105,"completed":125},"tokens":{"output":80}}`,
					"message/fork/fresh.json":  `{"id":"fresh","sessionID":"fork","role":"assistant","providerID":"p","modelID":"m","time":{"created":120,"completed":130},"tokens":{"output":80}}`,
					"part/fresh/step.json":     fmt.Sprintf(`{"id":"step","sessionID":"fork","messageID":"fresh","type":"step-finish","time":{"end":125},"tokens":%s}`, payload),
				} {
					writeLegacyRecord(t, r.legacyRoot, path, data)
				}
			}
			index := openCodeIndex(t, r)
			all := collectIndex(t, index.ReadTokenUsageBatch)
			got := make(entity.TokenUsageTotals)
			for _, row := range all {
				for _, event := range row.Events {
					if row.Ref.ID == "fork" && (event.At != wantAt || event.Usage != wantUsage || event.Project != "/work/index" || event.Model != "p/m") {
						t.Fatalf("invalid fork contribution: %+v", event)
					}
					if !event.At.After(wantAt) {
						got.Add(entity.TokenUsageKey{Agent: row.Ref.Source, Model: event.Model, Project: event.Project}, event.Usage)
					}
				}
			}
			want, err := r.ReadTokenUsage(t.Context(), time.Time{}, wantAt)
			if err != nil || len(want) != 1 || !maps.Equal(got, want) {
				t.Fatalf("index usage = %+v, direct = %+v, %v", got, want, err)
			}
		})
	}
}

func TestOpenCodeIndexRejectsAnInvalidUsageReplacement(t *testing.T) {
	db, path := fixture(t, false)
	source := openCodeIndex(t, NewSessionRepository(path))
	execute(t, db, `INSERT INTO session_message VALUES ('invalid','main','assistant',10,125,125,
		'{"time":{"completed":125},"tokens":{"output":-1}}')`)
	batch, err := source.ReadTokenUsageBatch(t.Context(), "", 10)
	if err == nil || len(batch.Upserts) != 0 || batch.NextCursor != "" {
		t.Fatalf("invalid counters produced an authoritative replacement: %+v, %v", batch, err)
	}
	execute(t, db, "DELETE FROM session_message WHERE id='invalid'")
	if all := collectIndex(t, source.ReadTokenUsageBatch); len(all) != 3 || len(all[2].Events) != 1 {
		t.Fatalf("retry after correcting counters = %+v", all)
	}
}

func TestLegacyIndexSkipsInvalidCandidateWithoutLosingItsPosition(t *testing.T) {
	r := &SessionRepository{legacyRoot: t.TempDir()}
	writeLegacyRecord(t, r.legacyRoot, "session/proj/aaa.json", `{"id":`)
	writeLegacyRecord(t, r.legacyRoot, "session/proj/ses_old.json", `{"id":"ses_old","projectID":"proj","parentID":"ses_parent","directory":"/work/old","time":{"created":100,"updated":110}}`)
	writeLegacyRecord(t, r.legacyRoot, "session/proj/ses_parent.json", `{"id":"ses_parent","projectID":"proj","title":"Parent"}`)
	writeLegacyRecord(t, r.legacyRoot, "message/ses_old/msg_old.json", `{"id":"msg_old","sessionID":"ses_old","role":"user","time":{"created":110}}`)
	writeLegacyRecord(t, r.legacyRoot, "part/msg_old/prt_old.json", `{"id":"prt_old","messageID":"msg_old","sessionID":"ses_old","type":"text","text":"<system-reminder>internal</system-reminder>Archived prompt"}`)
	source := openCodeIndex(t, r)
	batch, err := source.ReadCatalogBatch(t.Context(), "", 1)
	if err != nil || len(batch.Upserts) != 0 || !batch.HasMore || batch.NextCursor == "" {
		t.Fatalf("legacy first page = %+v, %v", batch, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := source.ReadCatalogBatch(ctx, batch.NextCursor, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled legacy read returned %v", err)
	}
	r = &SessionRepository{legacyRoot: r.legacyRoot}
	rest, _ := collectIndexPass(t, openCodeIndex(t, r).ReadCatalogBatch, batch.NextCursor)
	want, err := r.List(t.Context())
	if err != nil || len(rest) != 2 || len(want) != 2 || rest[0].Metadata != want[0] || rest[1].Metadata != want[1] {
		t.Fatalf("resumed legacy catalog = %+v, direct = %+v, %v", rest, want, err)
	}
	entries := collectIndex(t, source.ReadTranscriptBatch)
	if len(entries) != 2 || len(entries[0].Entries) != 1 || entries[0].Entries[0].Text != "Archived prompt" || len(entries[1].Entries) != 0 {
		t.Fatalf("legacy transcript = %+v", entries)
	}
}

func collectIndex[T any](t *testing.T, read func(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[T], error)) []T {
	t.Helper()
	out, _ := collectIndexPass(t, read, "")
	return out
}

func collectIndexPass[T any](t *testing.T, read func(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[T], error), cursor entity.SessionIndexCursor) ([]T, entity.SessionIndexCursor) {
	t.Helper()
	var all []T
	for range 20 {
		batch, err := read(t.Context(), cursor, 1)
		if err != nil || len(batch.Upserts) > 1 || len(batch.Removed) > 0 || (batch.HasMore || len(batch.Upserts) > 0) && batch.NextCursor == cursor {
			t.Fatalf("invalid index page = %+v, %v", batch, err)
		}
		all = append(all, batch.Upserts...)
		if !batch.HasMore {
			return all, batch.NextCursor
		}
		cursor = batch.NextCursor
	}
	t.Fatal("index pass did not finish")
	return nil, ""
}

func TestLegacyIndexKeepsTheFirstValidSessionOwnerAcrossPages(t *testing.T) {
	r := &SessionRepository{legacyRoot: t.TempDir()}
	for path, data := range map[string]string{
		"session/a-invalid/parent.json":  `{"id":"incorrect","projectID":"a-invalid"}`,
		"session/b-first/parent.json":    `{"id":"parent","projectID":"b-first","directory":"/first","title":"First owner","time":{"created":100}}`,
		"session/z-copy/parent.json":     `{"id":"parent","projectID":"z-copy","directory":"/copy","title":"Copied owner","time":{"created":100}}`,
		"session/z-copy/child.json":      `{"id":"child","projectID":"z-copy","parentID":"parent","title":"Visible child"}`,
		"message/parent/msg_parent.json": `{"id":"msg_parent","sessionID":"parent","role":"assistant","time":{"created":110,"completed":125},"tokens":{"output":12}}`,
		"message/child/msg_child.json":   `{"id":"msg_child","sessionID":"child","role":"user","time":{"created":120}}`,
		"part/msg_child/entry.json":      `{"id":"entry","messageID":"msg_child","sessionID":"child","type":"text","text":"prompt"}`,
	} {
		writeLegacyRecord(t, r.legacyRoot, path, data)
	}
	source := openCodeIndex(t, r)
	catalog := collectIndex(t, source.ReadCatalogBatch)
	if len(catalog) != 2 || catalog[1].Metadata.Ref.ID != "parent" || catalog[1].Metadata.Title != "First owner" {
		t.Fatalf("later duplicate displaced the hidden parent: %+v", catalog)
	}
	usage := collectIndex(t, source.ReadTokenUsageBatch)
	if len(usage) != 2 || usage[0].Ref.ID != "parent" || len(usage[0].Events) != 1 || usage[0].Events[0].Project != "/first" {
		t.Fatalf("later duplicate displaced the usage owner: %+v", usage)
	}
}

func TestLegacyIndexRejectsIncompleteNestedRecords(t *testing.T) {
	for _, path := range []string{"message/ses_ok/incomplete.json", "part/msg_ok/incomplete.json"} {
		t.Run(path, func(t *testing.T) {
			r := &SessionRepository{legacyRoot: t.TempDir()}
			writeLegacyRecord(t, r.legacyRoot, "session/proj/ses_ok.json", `{"id":"ses_ok","projectID":"proj","time":{"created":100}}`)
			writeLegacyRecord(t, r.legacyRoot, "message/ses_ok/msg_ok.json", `{"id":"msg_ok","sessionID":"ses_ok","role":"assistant","time":{"created":110,"completed":120},"tokens":{"output":3}}`)
			writeLegacyRecord(t, r.legacyRoot, "part/msg_ok/text.json", `{"id":"text","sessionID":"ses_ok","messageID":"msg_ok","type":"text","text":"valid answer"}`)
			writeLegacyRecord(t, r.legacyRoot, path, `{"id":`)
			index := openCodeIndex(t, r)
			ctx := t.Context()
			if got, err := r.Get(ctx, "ses_ok"); err != nil || len(got.Entries) != 1 {
				t.Fatalf("inspection should keep its readable entries: %+v, %v", got, err)
			}
			transcript, err := index.ReadTranscriptBatch(ctx, "", 1)
			if err == nil || transcript.NextCursor != "" || len(transcript.Upserts) != 0 {
				t.Errorf("incomplete transcript became a replacement: %+v, %v", transcript, err)
			}
			usage, err := index.ReadTokenUsageBatch(ctx, "", 1)
			if err == nil || usage.NextCursor != "" || len(usage.Upserts) != 0 {
				t.Errorf("incomplete usage became a replacement: %+v, %v", usage, err)
			}
		})
	}
}
