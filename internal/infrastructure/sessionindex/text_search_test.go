package sessionindex_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionindex"
)

type countedTextStore struct {
	*sessionindex.Repository
	read []string
}

func (s *countedTextStore) MatchIndexedTranscriptsWithLiteral(ctx context.Context, scope entity.SessionIndexScope, ids []string, literal string, match func(entity.SessionEntry) bool) (hits, covered []string, err error) {
	return s.Repository.MatchIndexedTranscriptsWithLiteral(ctx, scope, ids, literal, func(entry entity.SessionEntry) bool {
		s.read = append(s.read, entry.Text)
		return match(entry)
	})
}

type textProvider struct {
	scope entity.SessionIndexScope
	raw   map[string]string
}

func (p textProvider) IndexScope() entity.SessionIndexScope { return p.scope }
func (p textProvider) Source() entity.SessionSource         { return p.scope.Source }
func (p textProvider) ReadTranscriptBatch(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return entity.SessionIndexBatch[entity.IndexedTranscript]{}, nil
}
func (p textProvider) MatchTranscripts(_ context.Context, ids []string, match func(entity.SessionEntry) bool) (hits []string, err error) {
	for _, id := range ids {
		if text, ok := p.raw[id]; ok && match(searchMessage(text)) {
			hits = append(hits, id)
		}
	}
	return hits, nil
}

func searchMessage(text string) entity.SessionEntry {
	return entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "user", Text: text}
}

func searchRow(id, revision string, entries ...entity.SessionEntry) entity.IndexedTranscript {
	return entity.IndexedTranscript{Ref: ref(id), Revision: revision, Entries: entries}
}

func TestIndexedSearchFiltersCandidatesWithoutChangingExactMatches(t *testing.T) {
	ctx := t.Context()
	store := &countedTextStore{Repository: openIndex(t, indexPath(t))}
	const wanted = "before\x00\nKelvin ſigned Σigma\n50%_off\\road \"AND\" 😀漢字 after"
	rows := []entity.IndexedTranscript{
		searchRow("wanted", "r1", searchMessage(wanted)),
		searchRow("noise", "r1", searchMessage("nothing to report")),
		searchRow("tool", "r1", entity.SessionEntry{Kind: entity.SessionEntryToolResult, Text: wanted}),
		searchRow("split", "r1", searchMessage("split"), searchMessage("text")),
		searchRow("empty", "r1"),
	}
	must(t, store.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTranscript]{Upserts: rows}))
	provider := textProvider{scope: primary, raw: map[string]string{"raw": "KELVIN with no indexed transcript", "empty": "KELVIN shouldn't be searched here"}}
	index := usecases.NewSessionIndexUseCase(store, nil, []ports.SessionTranscriptIndexSource{provider}, nil, nil, nil, usecases.NewSessionSearchUseCase([]ports.SessionTranscriptRepository{provider}), usecases.TokenUsageUseCase{})
	refs := []entity.SessionRef{ref("noise"), ref("wanted"), ref("tool"), ref("split"), ref("empty"), ref("raw")}
	for _, tc := range []struct {
		pattern string
		want    []string
	}{
		{pattern: "kelvin", want: []string{"wanted", "raw"}},
		{pattern: "%kelvin signed σigma%", want: []string{"wanted"}},
		{pattern: `50\%\_off\\road "and"`, want: []string{"wanted"}},
		{pattern: "%_😀漢字 after", want: []string{"wanted"}},
		{pattern: "kelvin%", want: []string{"raw"}},
		{pattern: "%ke%", want: []string{"wanted", "raw"}},
		{pattern: "re\x00\nK", want: []string{"wanted"}},
		{pattern: "split\ntext"}, // A candidate phrase can span entries; exact matches cannot.
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			store.read = nil
			pattern, err := usecases.CompileSearchPattern(tc.pattern)
			must(t, err)
			hits, err := index.Search(ctx, pattern, refs)
			must(t, err)
			var got []string
			for r := range hits {
				got = append(got, r.ID)
			}
			slices.Sort(got)
			slices.Sort(tc.want)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("hits=%v, want %v", got, tc.want)
			}
			if tc.pattern == "kelvin" && !slices.Equal(store.read, []string{wanted}) {
				t.Fatalf("exact matcher opened %q, want just the single plausible transcript", store.read)
			}
		})
	}
}

func TestTranscriptSearchBackfillsLegacySnapshotsAndInvalidatesProofOnRewrite(t *testing.T) {
	ctx := t.Context()
	path := indexPath(t)
	r := openIndex(t, path)
	seed := entity.SessionIndexBatch[entity.IndexedTranscript]{
		Upserts: []entity.IndexedTranscript{searchRow("live", "same-revision", searchMessage("old keyword"))},
	}
	must(t, r.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{}, seed))
	must(t, r.ApplyTranscriptBatch(ctx, archive, ports.SessionIndexCheckpoint{}, seed))
	db, err := sql.Open("sqlite", path)
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	// Simulate older processes still writing compressed snapshots without
	// maintaining any auxiliary search data, including an opaque reused revision.
	legacyWrite := func(id, text string) {
		t.Helper()
		var buf bytes.Buffer
		writer := gzip.NewWriter(&buf)
		must(t, json.NewEncoder(writer).Encode(searchMessage(text)))
		must(t, writer.Close())
		_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO transcript VALUES (?, ?, ?, ?, ?)`, primary.Source, primary.StoreID, id, "same-revision", buf.Bytes())
		must(t, err)
	}
	legacyWrite("live", "fresh needle")
	var ids []string
	for i := range 17 {
		id := "backfill-" + strconv.Itoa(i)
		ids = append(ids, id)
		legacyWrite(id, "unrelated")
	}
	r2 := openIndex(t, path)
	store := &countedTextStore{Repository: r2}
	provider := textProvider{scope: primary}
	index := usecases.NewSessionIndexUseCase(store, nil, []ports.SessionTranscriptIndexSource{provider}, nil, nil, nil, usecases.SessionSearchUseCase{}, usecases.TokenUsageUseCase{})
	find := func(scope entity.SessionIndexScope, ids []string, text string) (hits, covered []string) {
		t.Helper()
		pattern, err := usecases.CompileSearchPattern(text)
		must(t, err)
		store.read = nil
		hits, covered, err = store.MatchIndexedTranscriptsWithLiteral(ctx, scope, ids, text, func(entry entity.SessionEntry) bool {
			s, ok := transcript.MessageText(entry)
			return ok && pattern.Match(s)
		})
		must(t, err)
		return hits, covered
	}
	if hits, covered := find(primary, []string{"live", "missing"}, "fresh needle"); !slices.Equal(hits, []string{"live"}) || !slices.Equal(covered, hits) {
		t.Fatalf("legacy transcript or missing coverage: hits=%v, covered=%v", hits, covered)
	}
	update, err := index.Step(ctx) // poll the provider first
	must(t, err)
	if !update.More {
		t.Fatal("provider step did not schedule legacy backfill")
	}
	update, err = index.Step(ctx)
	must(t, err)
	_, covered := find(primary, ids, "no such text")
	if !update.More || len(store.read) == 0 || len(store.read) >= len(ids) || len(covered) != len(ids) {
		t.Fatalf("backfill was not bounded: more=%t, read=%d, covered=%d", update.More, len(store.read), len(covered))
	}
	for update.More {
		update, err = index.Step(ctx)
		must(t, err)
	}
	_, covered = find(primary, ids, "no such text")
	if len(store.read) != 0 || len(covered) != len(ids) {
		t.Fatalf("backfill incomplete: read=%d, covered=%d", len(store.read), len(covered))
	}

	cp, err := r2.Checkpoint(ctx, primary, entity.SessionIndexTranscript)
	must(t, err)
	seed.Upserts = []entity.IndexedTranscript{searchRow("live", "new", searchMessage("current term"))}
	must(t, r2.ApplyTranscriptBatch(ctx, primary, cp, seed))
	if hits, covered := find(primary, []string{"live"}, "fresh needle"); len(hits) != 0 || len(covered) != 1 || len(store.read) != 0 {
		t.Fatalf("revision retained stale candidates: hits=%v, covered=%v, read=%q", hits, covered, store.read)
	}
	if hits, _ := find(primary, []string{"live"}, "current term"); !slices.Equal(hits, []string{"live"}) {
		t.Fatalf("replacement not searchable: %v", hits)
	}
	err = r2.ApplyTranscriptBatch(ctx, primary, cp, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Removed: []entity.SessionRef{ref("live")},
		Upserts: []entity.IndexedTranscript{{Ref: entity.SessionRef{Source: entity.SessionSourceKimi, ID: "invalid"}}},
	})
	if err == nil {
		t.Fatal("wrong-source replacement unexpectedly committed")
	}
	if hits, _ := find(primary, []string{"live"}, "current term"); !slices.Equal(hits, []string{"live"}) {
		t.Fatalf("failed batch removed searchable snapshot: %v", hits)
	}
	must(t, r2.ApplyTranscriptBatch(ctx, primary, cp, entity.SessionIndexBatch[entity.IndexedTranscript]{Removed: []entity.SessionRef{ref("live")}}))
	if hits, covered := find(primary, []string{"live"}, "current term"); len(hits)+len(covered) != 0 {
		t.Fatalf("removed session: hits=%v, covered=%v", hits, covered)
	}
	countMatches := func(query string) int {
		t.Helper()
		var count int
		must(t, db.QueryRowContext(ctx, `SELECT count(*) FROM transcript_trigram WHERE transcript_trigram MATCH ?`, query).Scan(&count))
		return count
	}
	if n := countMatches(`"CURRENT TERM"`); n != 0 {
		t.Fatalf("removal left %d trigram rows", n)
	}
	if hits, _ := find(archive, []string{"live"}, "old keyword"); !slices.Equal(hits, []string{"live"}) {
		t.Fatalf("primary mutation altered archive: %v", hits)
	}
	must(t, r2.ForgetSessions(ctx, archive, []entity.SessionRef{ref("live")}))
	if n := countMatches(`"OLD KEYWORD"`); n != 0 {
		t.Fatalf("forget left %d trigram rows", n)
	}
}

func TestOversizedTranscriptRemainsSearchableWithoutATrigramProjection(t *testing.T) {
	ctx := t.Context()
	store := &countedTextStore{Repository: openIndex(t, indexPath(t))}
	message := strings.Repeat("x", 2<<20) + "needle at the end"
	must(t, store.ApplyTranscriptBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedTranscript]{
		Upserts: []entity.IndexedTranscript{searchRow("large", "r1", searchMessage(message))},
	}))
	find := func(literal string, wantHit bool) {
		t.Helper()
		store.read = nil
		hits, covered, err := store.MatchIndexedTranscriptsWithLiteral(ctx, primary, []string{"large"}, literal, func(entry entity.SessionEntry) bool {
			return strings.Contains(entry.Text, literal)
		})
		must(t, err)
		if len(store.read) != 1 || !slices.Equal(covered, []string{"large"}) || (len(hits) == 1) != wantHit {
			t.Fatalf("oversized transcript lost its exact-scan fallback: matched=%v, covered=%v, read=%d", hits, covered, len(store.read))
		}
	}
	find("not present", false)
	_, _, err := store.BackfillTranscriptSearch(ctx, primary, "", 16)
	must(t, err)
	find("not present", false)
	find("needle at the end", true)
}
