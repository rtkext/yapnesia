package usecases

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

var indexScope = entity.SessionIndexScope{Source: entity.SessionSourceCodex, StoreID: "test"}

type indexTestStore struct {
	ports.SessionIndexStore
	catalog     func([]entity.SessionIndexScope, int) ([]entity.IndexedSession, error)
	inspection  *entity.SessionInspection
	match       func(string, func(entity.SessionEntry) bool) (bool, bool)
	matchErr    error
	usage       entity.TokenUsageTotals
	usageErr    error
	checkpoints map[entity.SessionIndexProjection]ports.SessionIndexCheckpoint
	progress    map[entity.SessionIndexProjection]bool
}

func (s *indexTestStore) ListCatalog(_ context.Context, scopes []entity.SessionIndexScope, limit int) ([]entity.IndexedSession, error) {
	return s.catalog(scopes, limit)
}

func (s *indexTestStore) ReadInspection(context.Context, entity.SessionIndexScope, entity.SessionRef) (*entity.SessionInspection, error) {
	return s.inspection, nil
}

func (s *indexTestStore) ReadCatalogSession(context.Context, entity.SessionIndexScope, entity.SessionRef) (*entity.IndexedSession, error) {
	return nil, nil
}

func (s *indexTestStore) MatchIndexedTranscripts(_ context.Context, _ entity.SessionIndexScope, ids []string, match func(entity.SessionEntry) bool) (hits, covered []string, err error) {
	for _, id := range ids {
		hit, known := s.match(id, match)
		if known {
			covered = append(covered, id)
		}
		if hit {
			hits = append(hits, id)
		}
	}
	return hits, covered, s.matchErr
}

func (s *indexTestStore) ReadIndexedUsage(context.Context, []entity.SessionIndexScope, time.Time, time.Time) (entity.TokenUsageTotals, error) {
	return s.usage, s.usageErr
}

func (s *indexTestStore) Checkpoint(_ context.Context, _ entity.SessionIndexScope, projection entity.SessionIndexProjection) (ports.SessionIndexCheckpoint, error) {
	return s.checkpoints[projection], nil
}

func (s *indexTestStore) Progress(_ context.Context, _ entity.SessionIndexScope, projection entity.SessionIndexProjection) (ports.SessionIndexProgress, error) {
	return ports.SessionIndexProgress{Complete: s.progress[projection]}, nil
}

func (s *indexTestStore) apply(projection entity.SessionIndexProjection, expected ports.SessionIndexCheckpoint, next entity.SessionIndexCursor, more bool) error {
	if s.checkpoints[projection] != expected {
		return ports.ErrIndexCursorConflict
	}
	expected.Cursor = next
	s.checkpoints[projection] = expected
	s.progress[projection] = s.progress[projection] || !more
	return nil
}

func (s *indexTestStore) ApplyCatalogBatch(_ context.Context, _ entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedSession]) error {
	return s.apply(entity.SessionIndexCatalog, expected, batch.NextCursor, batch.HasMore)
}

func (s *indexTestStore) ApplyTranscriptBatch(_ context.Context, _ entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTranscript]) error {
	return s.apply(entity.SessionIndexTranscript, expected, batch.NextCursor, batch.HasMore)
}

func (s *indexTestStore) ApplyTokenUsageBatch(_ context.Context, _ entity.SessionIndexScope, expected ports.SessionIndexCheckpoint, batch entity.SessionIndexBatch[entity.IndexedTokenUsage]) error {
	return s.apply(entity.SessionIndexTokenUsage, expected, batch.NextCursor, batch.HasMore)
}

type indexGetter func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error)

func (g indexGetter) Execute(ctx context.Context, source entity.SessionSource) ([]entity.SessionMetadata, error) {
	return g(ctx, source)
}

type indexProvider struct {
	// All calls go through read; nil guards tests that must not scan sources.
	read func(entity.SessionIndexProjection, entity.SessionIndexCursor, int) (bool, error)
}

func (p indexProvider) IndexScope() entity.SessionIndexScope { return indexScope }

func testIndexBatch[T any](p indexProvider, projection entity.SessionIndexProjection, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[T], error) {
	more, err := p.read(projection, cursor, limit)
	return entity.SessionIndexBatch[T]{NextCursor: cursor + "next", HasMore: more}, err
}

func (p indexProvider) ReadCatalogBatch(_ context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	return testIndexBatch[entity.IndexedSession](p, entity.SessionIndexCatalog, cursor, limit)
}

func (p indexProvider) ReadTranscriptBatch(_ context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return testIndexBatch[entity.IndexedTranscript](p, entity.SessionIndexTranscript, cursor, limit)
}

func (p indexProvider) ReadTokenUsageBatch(_ context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
	return testIndexBatch[entity.IndexedTokenUsage](p, entity.SessionIndexTokenUsage, cursor, limit)
}

func TestIndexCatalogColdCacheDoesNotTriggerRawHistory(t *testing.T) {
	ref := entity.SessionRef{Source: entity.SessionSourceAntigravity, ID: "raw"}
	cacheErr := errors.New("unavailable cache")
	for _, unavailable := range []bool{false, true} {
		store := &indexTestStore{catalog: func(scopes []entity.SessionIndexScope, limit int) ([]entity.IndexedSession, error) {
			if !slices.Equal(scopes, []entity.SessionIndexScope{indexScope}) || limit != 1 {
				t.Fatalf("catalog: scopes=%v limit=%d", scopes, limit)
			}
			if unavailable {
				return nil, cacheErr
			}
			return nil, nil
		}}
		scannedIndexed := false
		raw := indexGetter(func(_ context.Context, source entity.SessionSource) ([]entity.SessionMetadata, error) {
			if source == indexScope.Source {
				scannedIndexed = true
				return []entity.SessionMetadata{{Ref: entity.SessionRef{Source: source, ID: "older"}}}, nil
			}
			return []entity.SessionMetadata{{Ref: ref, StartedAt: time.Unix(1, 0)}}, nil
		})
		index := NewSessionIndexUseCase(store, []ports.SessionCatalogIndexSource{indexProvider{}}, nil, nil, raw, nil, SessionSearchUseCase{}, TokenUsageUseCase{})
		got, err := index.Catalog(t.Context(), []entity.SessionSource{indexScope.Source, ref.Source}, 1)
		if err != nil || len(got) != 1 || got[0].Ref != ref || scannedIndexed != unavailable {
			t.Fatalf("unavailable=%t catalog=%+v err=%v scanned indexed=%t", unavailable, got, err, scannedIndexed)
		}
	}
}

type indexRawInspector struct{ SessionInspectorUseCase }

func (i indexRawInspector) Execute(_ context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
	return entity.SessionInspection{Metadata: entity.SessionMetadata{Ref: ref}, Revision: "raw"}, nil
}

func TestIndexInspectPrefersEmptyCachedSnapshotAndFallsBackOnMiss(t *testing.T) {
	ref := entity.SessionRef{Source: indexScope.Source, ID: "s"}
	store := &indexTestStore{inspection: &entity.SessionInspection{Metadata: entity.SessionMetadata{Ref: ref}, Revision: "cached"}}
	index := NewSessionIndexUseCase(store, []ports.SessionCatalogIndexSource{indexProvider{}}, []ports.SessionTranscriptIndexSource{indexProvider{}}, nil, nil, indexRawInspector{}, SessionSearchUseCase{}, TokenUsageUseCase{})
	for _, revision := range []string{"cached", "raw"} {
		got, err := index.Inspect(t.Context(), ref)
		if err != nil || got.Revision != revision || got.Metadata.Ref != ref {
			t.Fatalf("want revision %q: inspection=%+v err=%v", revision, got, err)
		}
		store.inspection = nil
	}
}

type indexRawSearch struct{}

func (indexRawSearch) Source() entity.SessionSource { return indexScope.Source }

func (indexRawSearch) MatchTranscripts(_ context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	var hits []string
	for _, id := range ids {
		if match(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "user", Text: "needle"}) {
			hits = append(hits, id)
		}
	}
	return hits, nil
}

func TestIndexSearchKeepsCoveredSnapshotsWhenACacheReadFails(t *testing.T) {
	ref := func(id string) entity.SessionRef { return entity.SessionRef{Source: indexScope.Source, ID: id} }
	store := &indexTestStore{matchErr: errors.New("unreadable cache entry"), match: func(id string, match func(entity.SessionEntry) bool) (bool, bool) {
		switch id {
		case "tool":
			return match(entity.SessionEntry{Kind: entity.SessionEntryToolResult, Text: "Needle"}), true
		case "empty":
			return false, true
		case "cached":
			return match(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "NEEDLE"}), true
		default:
			return false, false
		}
	}}
	index := NewSessionIndexUseCase(store, nil, []ports.SessionTranscriptIndexSource{indexProvider{}}, nil, nil, nil, NewSessionSearchUseCase([]ports.SessionTranscriptRepository{indexRawSearch{}}), TokenUsageUseCase{})
	pattern, err := CompileSearchPattern("%needle%")
	if err != nil {
		t.Fatal(err)
	}
	hits, err := index.Search(t.Context(), pattern, []entity.SessionRef{ref("tool"), ref("empty"), ref("cached"), ref("raw")})
	if err != nil || len(hits) != 2 || !hits[ref("cached")] || !hits[ref("raw")] {
		t.Fatalf("hits=%v err=%v", hits, err)
	}
}

func TestIndexStatsKeepPartialTotalsWithoutDoubleCounting(t *testing.T) {
	indexed := entity.TokenUsageKey{Agent: indexScope.Source, Model: "indexed"}
	unindexed := entity.TokenUsageKey{Agent: entity.SessionSourceKimi, Model: "unindexed"}
	store := &indexTestStore{usage: entity.TokenUsageTotals{indexed: {Total: 7}}}
	raw := NewTokenUsageUseCase([]ports.TokenUsageRepository{
		tokenUsageRepo{source: indexed.Agent, rows: entity.TokenUsageTotals{indexed: {Total: 20}}},
		tokenUsageRepo{source: unindexed.Agent, rows: entity.TokenUsageTotals{unindexed: {Total: 3}}},
	})
	index := NewSessionIndexUseCase(store, nil, nil, []ports.SessionTokenUsageIndexSource{indexProvider{}}, nil, nil, SessionSearchUseCase{}, raw)
	for _, want := range []int64{7, 20} {
		rows, err := index.Stats(t.Context(), time.Time{}, time.Now())
		partial := want == 7
		if rows[indexed].Total != want || rows[unindexed].Total != 3 || (err != nil) != partial || errors.Is(err, ErrSessionIndexIncomplete) != partial {
			t.Fatalf("want indexed=%d partial=%t, rows=%v err=%v", want, partial, rows, err)
		}
		store.usageErr = errors.New("cache failure")
	}
}

func TestIndexStepPrioritizesCatalogAndUsageAndResumesFailedStreamOnNextPass(t *testing.T) {
	store := &indexTestStore{
		catalog: func([]entity.SessionIndexScope, int) ([]entity.IndexedSession, error) {
			return []entity.IndexedSession{{Metadata: entity.SessionMetadata{Ref: entity.SessionRef{Source: indexScope.Source, ID: "cached"}}}}, nil
		},
		checkpoints: map[entity.SessionIndexProjection]ports.SessionIndexCheckpoint{entity.SessionIndexCatalog: {Cursor: "previous"}},
		progress:    make(map[entity.SessionIndexProjection]bool),
	}
	broken := errors.New("temporarily unreadable")
	var visited []entity.SessionIndexProjection
	provider := indexProvider{read: func(projection entity.SessionIndexProjection, cursor entity.SessionIndexCursor, limit int) (bool, error) {
		visited = append(visited, projection)
		if limit <= 0 {
			t.Fatalf("invalid batch limit: %d", limit)
		}
		switch len(visited) {
		case 1:
			if projection != entity.SessionIndexCatalog || cursor != "previous" {
				t.Fatalf("first batch: projection=%q cursor=%q", projection, cursor)
			}
			return true, nil
		case 3, 5:
			if projection != entity.SessionIndexCatalog || cursor != "previousnext" {
				t.Fatalf("resumed catalog batch: projection=%q cursor=%q", projection, cursor)
			}
			if len(visited) == 3 {
				return true, broken
			}
		}
		return false, nil
	}}
	index := NewSessionIndexUseCase(store, []ports.SessionCatalogIndexSource{provider}, []ports.SessionTranscriptIndexSource{provider}, []ports.SessionTokenUsageIndexSource{provider}, nil, nil, SessionSearchUseCase{}, TokenUsageUseCase{})
	want := []SessionIndexUpdate{{More: true}, {Usage: true, More: true}, {Catalog: true, More: true}, {Transcript: true}, {Catalog: true, More: true}}
	for n, update := range want {
		got, err := index.Step(t.Context())
		if len(visited) != n+1 || got != update || (err != nil) != (n == 2) || errors.Is(err, broken) != (n == 2) {
			t.Fatalf("step %d: update=%+v want=%+v err=%v visited=%v", n, got, update, err, visited)
		}
		rows, err := index.Catalog(t.Context(), []entity.SessionSource{indexScope.Source}, 0)
		partial := n == 2 || n == 3
		if len(rows) != 1 || rows[0].Ref.ID != "cached" || (err != nil) != partial || errors.Is(err, broken) != partial {
			t.Fatalf("step %d: catalog=%+v partial=%t err=%v", n, rows, partial, err)
		}
	}
}

func TestIndexStatsReportWarmStreamFailureUntilNextSuccessfulPass(t *testing.T) {
	store := &indexTestStore{
		checkpoints: make(map[entity.SessionIndexProjection]ports.SessionIndexCheckpoint),
		progress:    map[entity.SessionIndexProjection]bool{entity.SessionIndexTokenUsage: true},
		usage:       entity.TokenUsageTotals{{Agent: indexScope.Source}: {Total: 7}},
	}
	unreadable := errors.New("unreadable usage source")
	reads := 0
	provider := indexProvider{read: func(entity.SessionIndexProjection, entity.SessionIndexCursor, int) (bool, error) {
		reads++
		if reads <= 2 {
			return false, unreadable
		}
		return reads == 3, nil
	}}
	index := NewSessionIndexUseCase(store, nil, nil, []ports.SessionTokenUsageIndexSource{provider}, nil, nil, SessionSearchUseCase{}, TokenUsageUseCase{})
	want := []SessionIndexUpdate{{Usage: true}, {}, {More: true}, {Usage: true}}
	for n, update := range want {
		step, stepErr := index.Step(t.Context())
		rows, err := index.Stats(t.Context(), time.Time{}, time.Now())
		if step != update || errors.Is(stepErr, unreadable) != (n < 2) ||
			rows[entity.TokenUsageKey{Agent: indexScope.Source}].Total != 7 ||
			(err != nil) != (n < 3) || errors.Is(err, unreadable) != (n < 3) {
			t.Fatalf("step %d: update=%+v want=%+v stepErr=%v rows=%v err=%v", n, step, update, stepErr, rows, err)
		}
	}
}

func TestIndexStepDefersBatchInvalidatedByConcurrentDelete(t *testing.T) {
	projection := entity.SessionIndexCatalog
	store := &indexTestStore{
		checkpoints: map[entity.SessionIndexProjection]ports.SessionIndexCheckpoint{projection: {Cursor: "previous", Epoch: 5}},
		progress:    make(map[entity.SessionIndexProjection]bool),
	}
	reads := 0
	provider := indexProvider{read: func(_ entity.SessionIndexProjection, cursor entity.SessionIndexCursor, _ int) (bool, error) {
		if cursor != "previous" {
			t.Fatalf("provider cursor = %q, want previous", cursor)
		}
		reads++
		if reads == 1 {
			// A different process confirms a delete since this raw read began.
			store.checkpoints[projection] = ports.SessionIndexCheckpoint{Cursor: "previous", Epoch: 6}
			return true, nil
		}
		return false, nil
	}}
	index := NewSessionIndexUseCase(store, []ports.SessionCatalogIndexSource{provider}, nil, nil, nil, nil, SessionSearchUseCase{}, TokenUsageUseCase{})
	if update, err := index.Step(t.Context()); err != nil || update != (SessionIndexUpdate{}) || reads != 1 {
		t.Fatalf("invalidated step = %+v, %v; reads=%d", update, err, reads)
	}
	if update, err := index.Step(t.Context()); err != nil || update != (SessionIndexUpdate{Catalog: true}) || reads != 2 {
		t.Fatalf("next pass = %+v, %v; reads=%d", update, err, reads)
	}
}
