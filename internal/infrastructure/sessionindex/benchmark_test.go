package sessionindex_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

func BenchmarkSessionIndexReads(b *testing.B) {
	const sessionsPerStore, eventsPerSession, batchSize = 10_000, 4, 256
	const previewID, previewEntries = "session-5000", 128
	const transcriptRevision, searchTerm = "transcript-r1", "incident-7392"
	ctx := context.Background()
	r := openIndex(b, indexPath(b))
	scopes := []entity.SessionIndexScope{primary, archive}
	ids := make([]string, sessionsPerStore)
	for i := range ids {
		ids[i] = "session-" + strconv.Itoa(i)
	}
	for _, scope := range scopes {
		for offset := 0; offset < sessionsPerStore; offset += batchSize {
			var catalogRows []entity.IndexedSession
			var transcriptRows []entity.IndexedTranscript
			var usageRows []entity.IndexedTokenUsage
			end := min(offset+batchSize, sessionsPerStore)
			for i := offset; i < end; i++ {
				started := at.Add(time.Duration(i) * time.Minute)
				id := ids[i]
				modified := started
				if scope == archive {
					modified = started.Add(time.Nanosecond)
				}
				catalogRows = append(catalogRows, catalog(id, scope.StoreID+"-catalog-r1", started, modified))
				entryCount := 4
				if id == previewID {
					entryCount = previewEntries
				}
				entries := make([]entity.SessionEntry, entryCount)
				for j := range entries {
					entries[j] = entity.SessionEntry{
						Kind: entity.SessionEntryMessage, Role: "user", Timestamp: started.Add(time.Duration(j) * time.Second),
						Text: "Check the latest build logs and summarize any changes to the deployment notes.",
					}
					if j%2 != 0 {
						entries[j].Role = "assistant"
						entries[j].Text = "The build finished successfully. The deployment notes explain how to restore a previous version."
					}
				}
				if scope == primary && (i == 0 || id == previewID || i == sessionsPerStore-1) {
					entries[len(entries)-1].Text = "A follow-up was filed as " + searchTerm + "."
				}
				transcriptRows = append(transcriptRows, entity.IndexedTranscript{Ref: ref(id), Revision: transcriptRevision, Entries: entries})
				var events []entity.TokenUsageEvent
				for e := range eventsPerSession {
					events = append(events, entity.TokenUsageEvent{
						At: started.Add(time.Duration(e) * time.Second), Model: fmt.Sprintf("model-%d", i%3),
						Project: fmt.Sprintf("/workspace/project-%d", i%50), Usage: entity.TokenUsage{Total: 1200, CacheableInput: 1100, CachedInput: 900},
					})
				}
				usageRows = append(usageRows, entity.IndexedTokenUsage{Ref: ref(id), Revision: "r1", Events: events})
			}
			var current ports.SessionIndexCheckpoint
			if offset != 0 {
				current.Cursor = entity.SessionIndexCursor(strconv.Itoa(offset))
			}
			next, more := entity.SessionIndexCursor(strconv.Itoa(end)), end < sessionsPerStore
			must(b, r.ApplyCatalogBatch(ctx, scope, current, entity.SessionIndexBatch[entity.IndexedSession]{
				Upserts: catalogRows, NextCursor: next, HasMore: more,
			}))
			must(b, r.ApplyTranscriptBatch(ctx, scope, current, entity.SessionIndexBatch[entity.IndexedTranscript]{
				Upserts: transcriptRows, NextCursor: next, HasMore: more,
			}))
			must(b, r.ApplyTokenUsageBatch(ctx, scope, current, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
				Upserts: usageRows, NextCursor: next, HasMore: more,
			}))
		}
	}
	const catalogSize = 2 * sessionsPerStore
	for _, read := range []struct {
		name        string
		limit, want int
	}{
		{"catalog_first_128", 128, 128},
		{"catalog_all", 0, catalogSize},
	} {
		b.Run(read.name, func(b *testing.B) {
			b.ReportAllocs()
			var rows []entity.IndexedSession
			var err error
			for b.Loop() {
				rows, err = r.ListCatalog(ctx, scopes, read.limit)
				must(b, err)
			}
			if len(rows) != read.want {
				b.Fatalf("catalog: have %d rows, want %d", len(rows), read.want)
			}
			if first := rows[0]; first.Metadata.Ref.ID != "session-9999" || first.Revision != "archive-catalog-r1" {
				b.Fatalf("newest catalog row = %+v", first)
			}
			last := rows[len(rows)-1]
			if read.limit == 0 && (last.Metadata.Ref.ID != "session-0" || last.Revision != "primary-catalog-r1") {
				b.Fatalf("oldest catalog row = %+v", last)
			}
		})
	}
	b.Run("cached_preview", func(b *testing.B) {
		target := ref(previewID)
		b.ReportAllocs()
		var inspection *entity.SessionInspection
		var err error
		for b.Loop() {
			inspection, err = r.ReadInspection(ctx, primary, target)
			must(b, err)
		}
		if inspection == nil || inspection.Metadata.Ref != target || inspection.Revision != transcriptRevision {
			b.Fatalf("cached inspection did not return %s at %s", previewID, transcriptRevision)
		}
		if len(inspection.Entries) != previewEntries || !strings.Contains(inspection.Entries[previewEntries-1].Text, searchTerm) {
			b.Fatalf("cached inspection did not return all %d entries with the search term in the last entry", previewEntries)
		}
	})
	b.Run("transcript_search_10k", func(b *testing.B) {
		pattern, err := usecases.CompileSearchPattern(searchTerm)
		must(b, err)
		match := func(entry entity.SessionEntry) bool {
			text, visible := transcript.MessageText(entry)
			return visible && pattern.Match(text)
		}
		for _, name := range []string{"scan", "trigram"} {
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				var hits, covered []string
				var err error
				for b.Loop() {
					if name == "scan" {
						hits, covered, err = r.MatchIndexedTranscripts(ctx, primary, ids, match)
					} else {
						hits, covered, err = r.MatchIndexedTranscriptsWithLiteral(ctx, primary, ids, searchTerm, match)
					}
					must(b, err)
				}
				slices.Sort(hits)
				if len(covered) != sessionsPerStore || !slices.Equal(hits, []string{"session-0", "session-5000", "session-9999"}) {
					b.Fatalf("search: %d covered, %d hits; want %d covered and three known hits", len(covered), len(hits), sessionsPerStore)
				}
			})
		}
	})
	until := at.Add(sessionsPerStore * time.Minute)
	for _, window := range []struct {
		name   string
		since  time.Time
		groups int
	}{
		{"usage_last_hour", until.Add(-time.Hour), 60},
		{"usage_all_time", time.Time{}, 150},
	} {
		b.Run(window.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := r.ReadIndexedUsage(ctx, scopes, window.since, until)
				must(b, err)
				if len(rows) != window.groups {
					b.Fatalf("usage: have %d groups, want %d", len(rows), window.groups)
				}
			}
		})
	}
	b.Run("catalog_upsert_16", func(b *testing.B) {
		checkpoint, err := r.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
		must(b, err)
		var batch entity.SessionIndexBatch[entity.IndexedSession]
		for i, id := range ids[:16] {
			batch.Upserts = append(batch.Upserts, catalog(id, "updated", at.Add(time.Duration(i)*time.Minute), until))
		}
		b.ReportAllocs()
		for i := 1; b.Loop(); i++ {
			// A fresh revision forces real replacements without growing the catalog.
			revision := "update-" + strconv.Itoa(i)
			batch.NextCursor = entity.SessionIndexCursor(revision)
			for j := range batch.Upserts {
				batch.Upserts[j].Revision = revision
			}
			must(b, r.ApplyCatalogBatch(ctx, primary, checkpoint, batch))
			checkpoint.Cursor = batch.NextCursor
		}
		saved, err := r.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
		must(b, err)
		if saved != checkpoint {
			b.Fatalf("checkpoint = %+v, want %+v", saved, checkpoint)
		}
		rows, err := r.ListCatalog(ctx, scopes, 0)
		must(b, err)
		if len(rows) != catalogSize {
			b.Fatalf("updated catalog: have %d rows, want %d", len(rows), catalogSize)
		}
		for _, row := range rows[:len(batch.Upserts)] {
			if row.Revision != string(saved.Cursor) {
				b.Fatalf("newest updated row %s has revision %q, want %q", row.Metadata.Ref.ID, row.Revision, saved.Cursor)
			}
		}
	})
}
