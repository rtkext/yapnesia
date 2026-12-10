package sessionindex_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionindex"
)

func seedEpisode(t testing.TB, r *sessionindex.Repository, scope entity.SessionIndexScope, id, revision string, entries ...entity.SessionEntry) {
	t.Helper()
	ctx := context.Background()
	cp, err := r.Checkpoint(ctx, scope, entity.SessionIndexCatalog)
	must(t, err)
	must(t, r.ApplyCatalogBatch(ctx, scope, cp, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{catalog(id, "catalog-"+revision, at, at)},
	}))
	cp, err = r.Checkpoint(ctx, scope, entity.SessionIndexTranscript)
	must(t, err)
	must(t, r.ApplyTranscriptBatch(ctx, scope, cp, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Upserts: []entity.IndexedTranscript{{Ref: ref(id), Revision: revision, Entries: entries}},
	}))
}

func episodeMessage(role, text string) entity.SessionEntry {
	return entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: role, Text: text}
}

func TestEpisodeSearchDeduplicatesAndOpensOriginalInItsStore(t *testing.T) {
	ctx := t.Context()
	r := openIndex(t, indexPath(t))
	seedEpisode(t, r, primary, "same", "x1",
		episodeMessage("user", "Почини восстановление журнала"),
		episodeMessage("assistant", "Checking the old decoder."),
		episodeMessage("user", "А если запись оборвана?"),
		episodeMessage("assistant", "The recovery rule is named in the patch.\n\n```go\nfunc OpenJournal() { /* salvagewatermark */ }\n```"),
		episodeMessage("assistant", "Another salvagewatermark mention."),
		episodeMessage("user", "New task: fix independent search"),
		episodeMessage("assistant", "Use src/query.go."),
		episodeMessage("assistant", "Done. Query works."),
	)
	seedEpisode(t, r, archive, "same", "y1", episodeMessage("user", "Update the archive README"))
	seedEpisode(t, r, primary, "a-first", "z1", episodeMessage("user", "Fix something unrelated"))
	scopes := []entity.SessionIndexScope{primary, archive}
	initial, err := r.EpisodeCandidates(ctx, scopes, "salvagewatermark", 10)
	must(t, err)
	if !initial.Pending || len(initial.Lexical) != 0 {
		t.Fatalf("unbuilt should be pending, got %+v", initial)
	}
	more, err := r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	if !more {
		t.Fatal("limit one must leave the remainder pending")
	}
	_, err = r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	_, err = r.BackfillEpisodes(ctx, archive, 1)
	must(t, err)

	hits, err := r.EpisodeCandidates(ctx, scopes, "`OpenJournal` salvagewatermark", 10)
	must(t, err)
	if hits.Pending || len(hits.Lexical) != 1 || len(hits.Structural) != 1 {
		t.Fatalf("wanted one episode in each channel, got %+v", hits)
	}
	anchor := hits.Structural[0].Anchor
	if anchor.Scope != primary || anchor.SessionID != "same" || anchor.Revision != "x1" ||
		anchor.Episode != 0 || anchor.Turn != 1 || anchor.Span.Entry != 3 || anchor.Span.Kind != entity.EpisodeCode {
		t.Fatalf("incorrect source anchor %+v", anchor)
	}
	if hit := hits.Structural[0]; hit.FirstEntry != 0 || hit.LastEntry != 4 || !hit.Activity.Equal(at) {
		t.Fatalf("wanted full episode range and catalog activity, got %+v", hit)
	}
	original, err := r.ReadEpisodeEvidence(ctx, anchor)
	must(t, err)
	if !strings.Contains(original, "func OpenJournal()") || strings.Contains(original, "Checking the old decoder") {
		t.Fatalf("wrong evidence: %q", original)
	}
	path, err := r.EpisodeCandidates(ctx, scopes, "how was src/query.go changed?", 10)
	must(t, err)
	if len(path.Structural) != 1 || path.Structural[0].Anchor.Episode != 1 || !path.Structural[0].Completed {
		t.Fatalf("incorrect path candidate: %+v", path)
	}
	isolated, err := r.EpisodeCandidates(ctx, []entity.SessionIndexScope{archive}, "OpenJournal", 10)
	must(t, err)
	if len(isolated.Lexical)+len(isolated.Structural) != 0 {
		t.Fatalf("hit escaped its configured store: %+v", isolated)
	}
}

func TestEpisodeProjectionDoesNotServeReplacedOrDeletedEvidence(t *testing.T) {
	ctx := t.Context()
	r := openIndex(t, indexPath(t))
	seedEpisode(t, r, primary, "journal", "one", episodeMessage("user", "journaloldterm"))
	_, err := r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	find := func(query string) entity.EpisodeCandidateLists {
		got, err := r.EpisodeCandidates(ctx, []entity.SessionIndexScope{primary}, query, 10)
		must(t, err)
		return got
	}
	lists := find("journaloldterm")
	if len(lists.Lexical) != 1 {
		t.Fatalf("missing original revision: %+v", lists)
	}
	anchor := lists.Lexical[0].Anchor
	seedEpisode(t, r, primary, "journal", "two", episodeMessage("user", "journalnewterm"))
	if _, err := r.ReadEpisodeEvidence(ctx, anchor); !errors.Is(err, ports.ErrEpisodeEvidenceStale) {
		t.Fatalf("old evidence was not rejected: %v", err)
	}
	if got := find("journaloldterm"); len(got.Lexical) != 0 || !got.Pending {
		t.Fatalf("replacement should invalidate search: %+v", got)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.BackfillEpisodes(canceled, primary, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled backfill returned %v", err)
	}
	_, err = r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	if got := find("journalnewterm"); len(got.Lexical) != 1 || got.Pending {
		t.Fatalf("replacement was not published: %+v", got)
	}
	must(t, r.ForgetSessions(ctx, primary, []entity.SessionRef{ref("journal")}))
	if got := find("journalnewterm"); len(got.Lexical) != 0 || got.Pending {
		t.Fatalf("deleted session remained searchable: %+v", got)
	}
}

func TestEpisodeSearchCanFindTermsAndPathsThatCrossTheChunkBudget(t *testing.T) {
	ctx := t.Context()
	r := openIndex(t, indexPath(t))
	fill := strings.Repeat("x ", 2046) + " "
	seedEpisode(t, r, primary, "journal", "one", episodeMessage("user", fill+"src/journal.go"),
		episodeMessage("assistant", fill+"boundaryidentifier"), episodeMessage("user", fill+"`OpenJournal`"))
	_, err := r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	for query, structural := range map[string]bool{"src/journal.go": true, "boundaryidentifier": false, "OpenJournal": true} {
		got, err := r.EpisodeCandidates(ctx, []entity.SessionIndexScope{primary}, query, 3)
		must(t, err)
		hits := got.Lexical
		if structural {
			hits = got.Structural
		}
		if len(hits) != 1 {
			t.Fatalf("%q not found in the complete source: %+v", query, got)
		}
		original, err := r.ReadEpisodeEvidence(ctx, hits[0].Anchor)
		must(t, err)
		if !strings.Contains(original, query) {
			t.Fatalf("wrong source for %q: %q", query, original)
		}
	}
}

func TestEpisodeBackfillResumesAStoreFromItsLegacyCache(t *testing.T) {
	ctx, path := t.Context(), indexPath(t)
	// This is the transcript shape written before episode tables or triggers exist.
	r := openIndex(t, path)
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{catalog("early", "cat", at, at), catalog("later", "cat", at, at)},
	}))
	must(t, r.Close())
	db, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = db.ExecContext(ctx, `DROP TRIGGER episode_queue_insert`)
	must(t, err)
	for id, word := range map[string]string{"early": "legacyprefix", "later": "legacysuffix"} {
		var packed bytes.Buffer
		writer := gzip.NewWriter(&packed)
		must(t, json.NewEncoder(writer).Encode(episodeMessage("user", word)))
		must(t, writer.Close())
		_, err := db.ExecContext(ctx, `INSERT INTO transcript (source, store, id, revision, entries) VALUES (?, ?, ?, ?, ?)`,
			primary.Source, primary.StoreID, id, "legacy", packed.Bytes())
		must(t, err)
	}
	must(t, db.Close())

	r = openIndex(t, path)
	find := func(query string) entity.EpisodeCandidateLists {
		result, err := r.EpisodeCandidates(ctx, []entity.SessionIndexScope{primary}, query, 3)
		must(t, err)
		return result
	}
	more, err := r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	if got := find("legacyprefix"); !more || !got.Pending || len(got.Lexical) != 1 {
		t.Fatalf("wrong first legacy page: more %t, candidates %+v", more, got)
	}
	must(t, r.Close())
	r = openIndex(t, path)
	more, err = r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	if got := find("legacysuffix"); more || got.Pending || len(got.Lexical) != 1 {
		t.Fatalf("wrong resumed legacy page: more %t, candidates %+v", more, got)
	}
	seedEpisode(t, r, primary, "early", "rewrite", episodeMessage("user", "rewrittenlegacy"))
	_, err = r.BackfillEpisodes(ctx, primary, 1)
	must(t, err)
	if got := find("rewrittenlegacy"); got.Pending || len(got.Lexical) != 1 {
		t.Fatalf("an earlier update must be enqueued after the seed scan: %+v", got)
	}
}
