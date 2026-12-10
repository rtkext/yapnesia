package sessionindex_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

type cachedEpisodeSource struct{ scope entity.SessionIndexScope }

func (s cachedEpisodeSource) IndexScope() entity.SessionIndexScope { return s.scope }
func (cachedEpisodeSource) ReadTranscriptBatch(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	panic("the benchmark must query only the local cache")
}

func BenchmarkEpisodeBaseline(b *testing.B) {
	var fixture struct {
		Sessions []struct {
			Store, ID string
			Entries   []entity.SessionEntry
		}
		Queries []struct {
			Group, Text, Store, Session, Evidence string
			Episode, Entry                        int
		}
	}
	raw, err := os.ReadFile("testdata/episode_baseline.json")
	must(b, err)
	must(b, json.Unmarshal(raw, &fixture))
	if len(fixture.Queries) != 12 {
		b.Fatal("the bilingual fixture must have twelve labeled queries")
	}

	ctx, path := b.Context(), indexPath(b)
	r := openIndex(b, path)
	scopes := []entity.SessionIndexScope{primary, archive}
	sourceText := make(map[[2]string][]entity.SessionEntry)
	for _, row := range fixture.Sessions {
		seedEpisode(b, r, entity.SessionIndexScope{Source: primary.Source, StoreID: row.Store}, row.ID, "fixture", row.Entries...)
		sourceText[[2]string{row.Store, row.ID}] = row.Entries
	}
	must(b, r.Close())
	r = openIndex(b, path)
	start := time.Now()
	for _, scope := range scopes {
		_, err := r.BackfillEpisodes(ctx, scope, 8)
		must(b, err)
	}
	indexTime := time.Since(start)
	must(b, r.Close())
	indexBytes := episodePageBytes(b, path)
	r = openIndex(b, path)
	u := usecases.NewSessionIndexUseCase(r, nil, []ports.SessionTranscriptIndexSource{
		cachedEpisodeSource{primary}, cachedEpisodeSource{archive},
	}, nil, nil, nil, usecases.SessionSearchUseCase{}, usecases.TokenUsageUseCase{})

	var episodeTop1, episodeTop3, evidenceTop3, sameLanguage, crossLanguage int
	for _, q := range fixture.Queries {
		entries := sourceText[[2]string{q.Store, q.Session}]
		if q.Entry < 0 || q.Entry >= len(entries) || q.Evidence == "" || !strings.Contains(entries[q.Entry].Text, q.Evidence) {
			b.Fatalf("invalid evidence label for %q", q.Text)
		}
		result, err := u.SearchEpisodes(ctx, q.Text, 3)
		must(b, err)
		for i, hit := range result.Hits {
			a := hit.Anchor
			if a.Scope.StoreID != q.Store || a.SessionID != q.Session || a.Episode != q.Episode {
				continue
			}
			episodeTop3++
			if i == 0 {
				episodeTop1++
			}
			if q.Group == "en-en" || q.Group == "ru-ru" {
				sameLanguage++
			} else {
				crossLanguage++
			}
			for _, evidence := range append([]entity.EpisodeAnchor{a}, hit.OtherEvidence...) {
				span := evidence.Span
				text := entries[q.Entry].Text
				if span.Entry == q.Entry && span.Start >= 0 && span.End >= span.Start && span.End <= len(text) &&
					strings.Contains(text[span.Start:span.End], q.Evidence) {
					evidenceTop3++
					break
				}
			}
			break
		}
	}
	if episodeTop3 == 0 {
		b.Fatal("queries found no labeled episodes; check the fixture and index before timing")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := u.SearchEpisodes(ctx, fixture.Queries[i%len(fixture.Queries)].Text, 3)
		must(b, err)
	}
	b.StopTimer()
	b.ReportMetric(float64(episodeTop1), "episode@1/12")
	b.ReportMetric(float64(episodeTop3), "episode@3/12")
	b.ReportMetric(float64(evidenceTop3), "evidence@3/12")
	b.ReportMetric(float64(sameLanguage), "same-language@3/6")
	b.ReportMetric(float64(crossLanguage), "cross-language@3/6")
	b.ReportMetric(float64(indexBytes), "projection-B")
	b.ReportMetric(float64(indexTime.Microseconds()), "index-us")
}

func episodePageBytes(b *testing.B, path string) int64 {
	b.Helper()
	db, err := sql.Open("sqlite", path)
	must(b, err)
	defer db.Close()
	var size int64
	must(b, db.QueryRowContext(b.Context(), `SELECT coalesce(sum(pgsize), 0) FROM dbstat
        WHERE name GLOB 'episode*' OR name IN (
            SELECT name FROM sqlite_schema WHERE type='index' AND tbl_name GLOB 'episode*'
        )`).Scan(&size))
	return size
}
