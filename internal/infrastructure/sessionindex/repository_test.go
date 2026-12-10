package sessionindex_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionindex"
)

var (
	primary = entity.SessionIndexScope{Source: entity.SessionSourceCodex, StoreID: "primary"}
	archive = entity.SessionIndexScope{Source: entity.SessionSourceCodex, StoreID: "archive"}
	at      = time.Date(2026, 12, 3, 10, 0, 0, 123, time.UTC)
)

func openIndex(t testing.TB, path string) *sessionindex.Repository {
	t.Helper()
	r := sessionindex.New(path)
	t.Cleanup(func() { must(t, r.Close()) })
	return r
}

func indexPath(t testing.TB) string {
	return filepath.Join(t.TempDir(), "cache", "sessions.sqlite")
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ref(id string) entity.SessionRef {
	return entity.SessionRef{Source: primary.Source, ID: id}
}

func catalog(id, revision string, started, modified time.Time) entity.IndexedSession {
	return entity.IndexedSession{
		Metadata: entity.SessionMetadata{Ref: ref(id), Title: id + " " + revision, StartedAt: started, ModifiedAt: modified},
		Locator:  "journal/" + id, Revision: revision,
	}
}

func TestCatalogReturnsMostRecentConfiguredRows(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{
			catalog("a", "primary", at, time.Time{}),
			catalog("z", "primary", at, time.Time{}),
			catalog("newest", "primary", at.Add(-time.Hour), at.Add(time.Nanosecond)),
		},
		NextCursor: "primary-catalog",
	}))
	must(t, r.ApplyCatalogBatch(ctx, archive, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts:    []entity.IndexedSession{catalog("a", "archive", at.Add(time.Hour), time.Time{})},
		NextCursor: "archive-catalog",
	}))
	rows, err := r.ListCatalog(ctx, []entity.SessionIndexScope{primary, primary}, 2)
	must(t, err)
	if len(rows) != 2 || rows[0].Metadata.Ref.ID != "newest" || rows[1].Metadata.Ref.ID != "a" || rows[1].Revision != "primary" {
		t.Fatalf("limited primary catalog: %+v", rows)
	}
	rows, err = r.ListCatalog(ctx, []entity.SessionIndexScope{primary, archive}, 2)
	must(t, err)
	if len(rows) != 2 || rows[0].Revision != "archive" || rows[1].Metadata.Ref.ID != "newest" {
		t.Fatalf("combined catalog: %+v", rows)
	}
	row, err := r.ReadCatalogSession(ctx, archive, ref("a"))
	must(t, err)
	if row == nil || row.Revision != "archive" || row.Locator != "journal/a" {
		t.Fatalf("archive session = %+v", row)
	}
}

func TestCatalogConflictAcrossConnectionsDoesNotChangeRows(t *testing.T) {
	ctx := context.Background()
	path := indexPath(t)
	first := openIndex(t, path)
	second := openIndex(t, path)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for id, r := range map[string]*sessionindex.Repository{"first": first, "second": second} {
		wg.Go(func() {
			errs <- r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
				Upserts:    []entity.IndexedSession{catalog(id, "r1", at, at)},
				NextCursor: entity.SessionIndexCursor(id),
			})
		})
	}
	wg.Wait()
	close(errs)
	var conflicts, successes int
	for err := range errs {
		switch {
		case errors.Is(err, ports.ErrIndexCursorConflict):
			conflicts++
		case err == nil:
			successes++
		default:
			t.Fatal(err)
		}
	}
	rows, err := first.ListCatalog(ctx, []entity.SessionIndexScope{primary}, 0)
	must(t, err)
	cursor, err := second.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	if successes != 1 || conflicts != 1 || len(rows) != 1 || rows[0].Metadata.Ref.ID != string(cursor.Cursor) {
		t.Fatalf("successes=%d conflicts=%d catalog=%+v checkpoint=%+v", successes, conflicts, rows, cursor)
	}
}

func TestFailedCatalogBatchRollsBackProjectionAndCursor(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts:    []entity.IndexedSession{catalog("old", "r1", at, at)},
		NextCursor: "saved",
	}))
	invalid := catalog("wrong-source", "r1", at, at)
	invalid.Metadata.Ref.Source = entity.SessionSourceKimi
	err := r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{Cursor: "saved"}, entity.SessionIndexBatch[entity.IndexedSession]{
		Removed:    []entity.SessionRef{ref("old")},
		Upserts:    []entity.IndexedSession{catalog("new", "r1", at, at), invalid},
		NextCursor: "unsaved",
	})
	if err == nil {
		t.Fatal("wrong-source metadata succeeded")
	}
	rows, err := r.ListCatalog(ctx, []entity.SessionIndexScope{primary}, 0)
	must(t, err)
	cursor, err := r.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	if len(rows) != 1 || rows[0].Metadata.Ref.ID != "old" || cursor.Cursor != "saved" {
		t.Fatalf("failed batch exposed catalog=%+v checkpoint=%+v", rows, cursor)
	}
}

func TestCompletedProgressSurvivesReopenAndAnotherPartialPass(t *testing.T) {
	ctx := context.Background()
	path := indexPath(t)
	r := openIndex(t, path)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("New opened index before use: %v", err)
	}
	progress, err := r.Progress(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	if progress.Complete || !progress.UpdatedAt.IsZero() {
		t.Fatalf("never indexed progress = %+v", progress)
	}
	for i, more := range []bool{true, false, true} {
		cursors := []entity.SessionIndexCursor{"", "partial", "complete", "next-partial"}
		must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{Cursor: cursors[i]}, entity.SessionIndexBatch[entity.IndexedSession]{
			NextCursor: cursors[i+1], HasMore: more,
		}))
		progress, err := r.Progress(ctx, primary, entity.SessionIndexCatalog)
		must(t, err)
		if progress.Complete != (i > 0) || progress.UpdatedAt.IsZero() {
			t.Fatalf("pass %d progress = %+v", i, progress)
		}
	}
	must(t, r.Close())
	for path, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(path)
		must(t, err)
		if info.Mode().Perm() != want {
			t.Fatalf("%s permissions=%o want=%o", path, info.Mode().Perm(), want)
		}
	}
	reopened := openIndex(t, path)
	progress, err = reopened.Progress(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	cursor, err := reopened.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	other, err := reopened.Progress(ctx, primary, entity.SessionIndexTranscript)
	must(t, err)
	if !progress.Complete || progress.UpdatedAt.IsZero() || cursor.Cursor != "next-partial" || other.Complete {
		t.Fatalf("reopened progress=%+v checkpoint=%+v other=%+v", progress, cursor, other)
	}
}

func TestIndexedTranscriptHitsSeparateEmptyAndMissing(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{
			catalog("hit", "catalog-r1", at, at),
			catalog("empty", "catalog-r1", at, at),
			catalog("missing", "catalog-r1", at, at),
		},
		NextCursor: "catalog",
	}))
	entry := entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "user", Timestamp: at, Text: "normalized α"}
	must(t, r.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Upserts: []entity.IndexedTranscript{
			{Ref: ref("hit"), Revision: "transcript-r1", Entries: []entity.SessionEntry{entry}},
			{Ref: ref("empty"), Revision: "empty-r1"},
		},
		NextCursor: "first",
	}))
	must(t, r.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{Cursor: "first"}, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Upserts:    []entity.IndexedTranscript{{Ref: ref("hit"), Revision: "transcript-r1"}},
		NextCursor: "same-revision",
	}))
	hits, covered, err := r.MatchIndexedTranscripts(ctx, primary, []string{"hit", "empty", "missing"}, func(candidate entity.SessionEntry) bool {
		return candidate.Text == entry.Text && candidate.Role == "user"
	})
	must(t, err)
	if !reflect.DeepEqual(hits, []string{"hit"}) || !reflect.DeepEqual(covered, []string{"hit", "empty"}) {
		t.Fatalf("hits=%v covered=%v", hits, covered)
	}
	for _, tc := range []struct {
		id, revision string
		entries      int
	}{{"hit", "transcript-r1", 1}, {"empty", "empty-r1", 0}, {"missing", "", 0}} {
		got, err := r.ReadInspection(ctx, primary, ref(tc.id))
		must(t, err)
		if tc.revision == "" {
			if got != nil {
				t.Fatalf("missing inspection = %+v", got)
			}
			continue
		}
		if got == nil || got.Revision != tc.revision || got.Metadata.Title != tc.id+" catalog-r1" || len(got.Entries) != tc.entries {
			t.Fatalf("%s inspection = %+v", tc.id, got)
		}
		if tc.entries == 1 && (!got.Entries[0].Timestamp.Equal(at) || got.Entries[0].Text != entry.Text) {
			t.Fatalf("inspection normalized entry = %+v", got.Entries[0])
		}
	}
	must(t, r.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{Cursor: "same-revision"}, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Removed:    []entity.SessionRef{ref("hit")},
		NextCursor: "removed",
	}))
	inspection, err := r.ReadInspection(ctx, primary, ref("hit"))
	must(t, err)
	catalog, err := r.ReadCatalogSession(ctx, primary, ref("hit"))
	must(t, err)
	if inspection != nil || catalog == nil {
		t.Fatalf("transcript removal touched wrong projection: inspection=%+v catalog=%+v", inspection, catalog)
	}
}

func TestUsageFiltersAtExactBoundsAndGroupsConfiguredStores(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	until := at.Add(time.Second)
	event := func(at time.Time, model, project string, tokens int64) entity.TokenUsageEvent {
		return entity.TokenUsageEvent{At: at, Model: model, Project: project, Usage: entity.TokenUsage{Total: tokens, CacheableInput: tokens / 2, CachedInput: tokens / 4}}
	}
	must(t, r.ApplyTokenUsageBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
		Upserts: []entity.IndexedTokenUsage{{Ref: ref("session"), Revision: "r1", Events: []entity.TokenUsageEvent{
			event(at.Add(-time.Nanosecond), "m", "repo", 16),
			event(at, "m", "repo/./", 4),
			event(until, "m", "repo", 12),
			event(until.Add(time.Nanosecond), "m", "repo", 32),
			event(at, "n", "", 8),
		}}},
		NextCursor: "primary-usage",
	}))
	must(t, r.ApplyTokenUsageBatch(ctx, archive, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
		Upserts:    []entity.IndexedTokenUsage{{Ref: ref("session"), Revision: "r1", Events: []entity.TokenUsageEvent{event(at, "m", "repo", 64)}}},
		NextCursor: "archive-usage",
	}))
	key := entity.TokenUsageKey{Agent: primary.Source, Model: "m", Project: "repo"}
	want := entity.TokenUsageTotals{
		key:                                 {Total: 16, CacheableInput: 8, CachedInput: 4},
		{Agent: primary.Source, Model: "n"}: {Total: 8, CacheableInput: 4, CachedInput: 2},
	}
	totals, err := r.ReadIndexedUsage(ctx, []entity.SessionIndexScope{primary, primary}, at, until)
	must(t, err)
	if !reflect.DeepEqual(totals, want) {
		t.Fatalf("bounded totals=%v want=%v", totals, want)
	}
	totals, err = r.ReadIndexedUsage(ctx, []entity.SessionIndexScope{primary, archive}, time.Time{}, until)
	must(t, err)
	if totals[key].Total != 96 {
		t.Fatalf("all-history totals=%v", totals)
	}

	must(t, r.ApplyTokenUsageBatch(ctx, primary, ports.SessionIndexCheckpoint{Cursor: "primary-usage"}, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
		Upserts:    []entity.IndexedTokenUsage{{Ref: ref("session"), Revision: "r2"}},
		NextCursor: "cleared",
	}))
	totals, err = r.ReadIndexedUsage(ctx, []entity.SessionIndexScope{primary, archive}, at, until)
	must(t, err)
	if len(totals) != 1 || totals[key].Total != 64 {
		t.Fatalf("empty usage replacement = %v", totals)
	}
}

func TestForgetSessionsLeavesOtherScopesAndCheckpoints(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	for _, scope := range []entity.SessionIndexScope{primary, archive} {
		child := catalog("child", "r1", at, at)
		child.Metadata.ParentRef = ref("same")
		must(t, r.ApplyCatalogBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
			Upserts: []entity.IndexedSession{catalog("same", "r1", at, at), child}, NextCursor: "catalog",
		}))
		must(t, r.ApplyTranscriptBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTranscript]{
			Upserts: []entity.IndexedTranscript{{Ref: ref("same"), Revision: "r1"}, {Ref: ref("child"), Revision: "r1"}}, NextCursor: "transcript",
		}))
		must(t, r.ApplyTokenUsageBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
			Upserts: []entity.IndexedTokenUsage{
				{Ref: ref("same"), Revision: "r1", Events: []entity.TokenUsageEvent{{At: at, Usage: entity.TokenUsage{Total: 4}}}},
				{Ref: ref("child"), Revision: "r1", Events: []entity.TokenUsageEvent{{At: at, Usage: entity.TokenUsage{Total: 8}}}},
			},
			NextCursor: "usage",
		}))
	}
	must(t, r.ForgetSessions(ctx, primary, []entity.SessionRef{ref("same")}))
	rows, err := r.ListCatalog(ctx, []entity.SessionIndexScope{primary, archive}, 0)
	must(t, err)
	_, covered, err := r.MatchIndexedTranscripts(ctx, primary, []string{"same", "child"}, func(entity.SessionEntry) bool { return false })
	must(t, err)
	totals, err := r.ReadIndexedUsage(ctx, []entity.SessionIndexScope{primary, archive}, at, at)
	must(t, err)
	cursor, err := r.Checkpoint(ctx, primary, entity.SessionIndexTokenUsage)
	must(t, err)
	if len(rows) != 2 || len(covered) != 0 || totals[entity.TokenUsageKey{Agent: primary.Source}].Total != 12 || cursor.Cursor != "usage" {
		t.Fatalf("catalog=%+v covered=%v usage=%v checkpoint=%+v", rows, covered, totals, cursor)
	}
}

func TestForgottenSessionCannotReappearFromStaleBatch(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	must(t, r.ForgetSessions(ctx, primary, []entity.SessionRef{ref("stale")}))
	fresh, err := r.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	must(t, r.ApplyCatalogBatch(ctx, primary, fresh, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{catalog("stale", "r1", at, at), catalog("live", "r1", at, at)}, NextCursor: "checkpoint",
	}))
	rows, err := r.ListCatalog(ctx, []entity.SessionIndexScope{primary}, 0)
	must(t, err)
	cursor, err := r.Checkpoint(ctx, primary, entity.SessionIndexCatalog)
	must(t, err)
	if len(rows) != 1 || rows[0].Metadata.Ref.ID != "live" || cursor.Cursor != "checkpoint" {
		t.Fatalf("stale batch exposed catalog=%+v checkpoint=%+v", rows, cursor)
	}
}

func TestIndexRefusesNonprivateParentWithoutChangingIt(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "public")
	must(t, os.Mkdir(path, 0o755))
	must(t, os.Chmod(path, 0o755))
	r := openIndex(t, filepath.Join(path, "index.sqlite"))
	if _, err := r.Progress(context.Background(), primary, entity.SessionIndexCatalog); err == nil {
		t.Fatal("index opened in non-private directory")
	}
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("existing directory permissions changed: %o", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(path, "index.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("index touched database in non-private directory: %v", err)
	}
}

func TestWarmIndexOpensWhileAnotherConnectionWrites(t *testing.T) {
	path := indexPath(t)
	r := openIndex(t, path)
	ctx := context.Background()
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{catalog("readable", "r1", at, at)}, NextCursor: "committed",
	}))
	writer, err := sql.Open("sqlite", path)
	must(t, err)
	defer writer.Close()
	conn, err := writer.Conn(ctx)
	must(t, err)
	defer conn.Close()
	_, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE")
	must(t, err)
	defer conn.ExecContext(ctx, "ROLLBACK")

	reader := openIndex(t, path)
	deadline, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	rows, err := reader.ListCatalog(deadline, []entity.SessionIndexScope{primary}, 1)
	must(t, err)
	if len(rows) != 1 || rows[0].Metadata.Ref.ID != "readable" {
		t.Fatalf("read catalog while write lock held: %+v", rows)
	}
}

func TestNativeDeleteRejectsStaleUsageForChildNotYetInCatalog(t *testing.T) {
	ctx := context.Background()
	path := indexPath(t)
	reader := openIndex(t, path)
	deleter := openIndex(t, path)
	must(t, reader.ApplyTokenUsageBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTokenUsage]{
		NextCursor: "saved",
	}))
	before, err := reader.Checkpoint(ctx, primary, entity.SessionIndexTokenUsage)
	must(t, err)
	batch := func(id string, total int64, next entity.SessionIndexCursor) entity.SessionIndexBatch[entity.IndexedTokenUsage] {
		return entity.SessionIndexBatch[entity.IndexedTokenUsage]{
			Upserts: []entity.IndexedTokenUsage{{
				Ref: ref(id), Revision: "r1", Events: []entity.TokenUsageEvent{{At: at, Usage: entity.TokenUsage{Total: total}}},
			}},
			NextCursor: next,
		}
	}
	stale := batch("not-in-catalog-child", 100, "stale")
	must(t, deleter.ForgetSessions(ctx, primary, []entity.SessionRef{ref("parent")}))
	if err := reader.ApplyTokenUsageBatch(ctx, primary, before, stale); !errors.Is(err, ports.ErrIndexCursorConflict) {
		t.Fatalf("applying pre-delete batch: %v", err)
	}
	fresh, err := reader.Checkpoint(ctx, primary, entity.SessionIndexTokenUsage)
	must(t, err)
	other, err := reader.Checkpoint(ctx, archive, entity.SessionIndexTokenUsage)
	must(t, err)
	if fresh.Cursor != "saved" || fresh.Epoch == before.Epoch || other != (ports.SessionIndexCheckpoint{}) {
		t.Fatalf("before=%+v new=%+v other=%+v", before, fresh, other)
	}
	must(t, reader.ApplyTokenUsageBatch(ctx, primary, fresh, batch("unrelated", 7, "resumed")))
	totals, err := reader.ReadIndexedUsage(ctx, []entity.SessionIndexScope{primary}, at, at)
	must(t, err)
	if got := totals[entity.TokenUsageKey{Agent: primary.Source}].Total; got != 7 {
		t.Fatalf("usage after continuation = %d, want 7", got)
	}
}
