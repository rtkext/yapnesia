package kimi

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionindex"
)

func BenchmarkKimiCatalog1000(b *testing.B) {
	const sessions, total = 1000, 1250
	const wire = `{"type":"context.append_message","message":{"role":"user","content":"Review the patch"}}` + "\n"
	home := b.TempDir()
	var journal strings.Builder
	for i := range sessions {
		id := fmt.Sprintf("session-%04d", i)
		dir := "sessions/work/" + id
		fmt.Fprintf(&journal, `{"sessionId":%q,"sessionDir":%q,"workDir":"/workspace/project"}`+"\n", id, dir)
		at := int64(1795900000000) + int64(i)*1000
		put(b, home, dir+"/state.json", fmt.Sprintf(`{"title":"Review %s","createdAt":%d,"updatedAt":%d}`, id, at, at+500))
		put(b, home, dir+"/agents/main/wire.jsonl", wire)
		if i%4 == 0 {
			put(b, home, dir+"/agents/agent-1/wire.jsonl", wire)
		}
	}
	put(b, home, indexJournal, journal.String())
	raw := NewSessionRepository(home)
	store := sessionindex.New(filepath.Join(b.TempDir(), "cache", "catalog.db"))
	b.Cleanup(func() { _ = store.Close() })
	index := usecases.NewSessionIndexUseCase(store, []ports.SessionCatalogIndexSource{raw}, nil, nil, nil, nil,
		usecases.SessionSearchUseCase{}, usecases.TokenUsageUseCase{})
	ctx := b.Context()
	for steps := 0; ; steps++ {
		if steps >= total {
			b.Fatal("catalog setup did not finish")
		}
		update, err := index.Step(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if !update.More {
			break
		}
	}

	sources := []entity.SessionSource{raw.Source()}
	for _, bench := range []struct {
		name string
		want int
		read func() ([]entity.SessionMetadata, error)
	}{
		{"raw_all", total, func() ([]entity.SessionMetadata, error) { return raw.List(ctx) }},
		{"indexed_all", total, func() ([]entity.SessionMetadata, error) { return index.Catalog(ctx, sources, 0) }},
		{"indexed_first_128", 128, func() ([]entity.SessionMetadata, error) { return index.Catalog(ctx, sources, 128) }},
	} {
		b.Run(bench.name, func(b *testing.B) {
			b.ReportAllocs()
			var rows []entity.SessionMetadata
			var err error
			for b.Loop() {
				rows, err = bench.read()
				if err != nil {
					b.Fatal(err)
				}
			}
			if len(rows) != bench.want || rows[0].Ref.ID != "session-0999" {
				b.Fatalf("expected %d newest-first rows, got %d", bench.want, len(rows))
			}
			if bench.want == total && rows[total-1].Ref.ID != "session-0000/agent-1" {
				b.Fatalf("last row = %s; want oldest subagent", rows[total-1].Ref.ID)
			}
		})
	}
}
