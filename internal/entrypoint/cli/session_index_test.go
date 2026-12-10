package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestLocalProvidersExposeAllThreeIndexStreamsThroughFx(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("KIMI_CODE_HOME", t.TempDir())
	t.Setenv("OPENCODE_DB", filepath.Join(t.TempDir(), "opencode.db"))
	type sources struct {
		fx.In

		Catalog     []ports.SessionCatalogIndexSource    `group:"session_repositories"`
		Transcripts []ports.SessionTranscriptIndexSource `group:"session_repositories"`
		Usage       []ports.SessionTokenUsageIndexSource `group:"session_repositories"`
	}
	var got sources
	app := NewApp(fx.NopLogger, fx.Invoke(func(s sources) { got = s }))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	catalog := make(map[entity.SessionSource]entity.SessionIndexScope)
	for _, source := range got.Catalog {
		scope := source.IndexScope()
		if scope.StoreID == "" {
			t.Fatalf("missing store identity: %+v", scope)
		}
		catalog[scope.Source] = scope
	}
	transcript, usage := make(map[entity.SessionIndexScope]bool), make(map[entity.SessionIndexScope]bool)
	for _, source := range got.Transcripts {
		transcript[source.IndexScope()] = true
	}
	for _, source := range got.Usage {
		usage[source.IndexScope()] = true
	}
	for _, source := range []entity.SessionSource{entity.SessionSourceCodex, entity.SessionSourceKimi, entity.SessionSourceOpenCode} {
		scope, ok := catalog[source]
		if !ok || !transcript[scope] || !usage[scope] {
			t.Errorf("missing grouped catalog/transcript/usage source for %s", source)
		}
	}
}

func TestBrowseIndexPersistsProviderDataAcrossFxRuns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	codex := filepath.Join(home, "codex")
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("KIMI_CODE_HOME", filepath.Join(home, "kimi"))
	t.Setenv("OPENCODE_DB", filepath.Join(home, "opencode.db"))
	journal := filepath.Join(codex, "sessions", "rollout-one.jsonl")
	if err := os.MkdirAll(filepath.Dir(journal), 0o700); err != nil {
		t.Fatal(err)
	}
	const log = `{"type":"session_meta","payload":{"id":"one","cwd":"/project","model":"gpt"}}
{"timestamp":"2026-12-03T11:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Remember the dragons"}]}}
{"timestamp":"2026-12-03T11:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":80,"cached_input_tokens":50,"output_tokens":20,"total_tokens":100}}}}
`
	if err := os.WriteFile(journal, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	start := func() (*fx.App, *usecases.SessionIndexUseCase, usecases.SessionInspectorUseCase) {
		t.Helper()
		var index *usecases.SessionIndexUseCase
		var inspector usecases.SessionInspectorUseCase
		app := NewApp(fx.NopLogger, fx.Populate(&index, &inspector))
		if err := app.Start(ctx); err != nil {
			t.Fatal(err)
		}
		return app, index, inspector
	}
	stop := func(app *fx.App) {
		t.Helper()
		if err := app.Stop(context.WithoutCancel(ctx)); err != nil {
			t.Fatal(err)
		}
	}
	app, index, _ := start()
	sources := []entity.SessionSource{entity.SessionSourceCodex}
	if rows, err := index.Catalog(ctx, sources, 128); err != nil || len(rows) != 0 {
		stop(app)
		t.Fatalf("cold catalog must not list raw files: %v, %v", rows, err)
	}
	for n := 0; ; n++ {
		step, err := index.Step(ctx)
		if err != nil || n >= 64 {
			stop(app)
			t.Fatalf("index step %d: %+v, %v", n, step, err)
		}
		if !step.More {
			break
		}
	}
	stop(app)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, "yapnesia", "session-index", "index.sqlite")); err != nil {
		t.Fatalf("index is not in the yapnesia cache: %v", err)
	}
	if err := os.Rename(journal, filepath.Join(home, "offline.jsonl")); err != nil {
		t.Fatal(err)
	}
	app, index, raw := start()
	defer stop(app)
	rows, err := index.Catalog(ctx, sources, 128)
	if err != nil || len(rows) != 1 || rows[0].Ref.ID != "one" || rows[0].CWD != "/project" {
		t.Fatalf("warm catalog should survive restart without raw history: %+v, %v", rows, err)
	}
	ref := rows[0].Ref
	detail, err := index.Inspect(ctx, ref)
	if err != nil || detail.Revision == "" || len(detail.Entries) != 1 || detail.Entries[0].Text != "Remember the dragons" {
		t.Fatalf("cached inspection = %+v, %v", detail, err)
	}
	if _, err := raw.Refresh(ctx, ref, detail.Revision); !errors.Is(err, ports.ErrSessionNotFound) {
		t.Fatalf("live inspection must bypass the index: %v", err)
	}
	pattern, err := usecases.CompileSearchPattern("%the dragon%")
	if err != nil {
		t.Fatal(err)
	}
	if hits, err := index.Search(ctx, pattern, []entity.SessionRef{ref}); err != nil || !hits[ref] {
		t.Fatalf("indexed search = %v, %v", hits, err)
	}
	since := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	until := since.AddDate(0, 0, 1)
	key := entity.TokenUsageKey{Agent: ref.Source, Model: "gpt", Project: "/project"}
	if totals, err := index.Stats(ctx, since, until); err != nil || totals[key] != (entity.TokenUsage{Total: 100, CacheableInput: 80, CachedInput: 50}) {
		t.Fatalf("indexed statistics = %+v, %v", totals, err)
	}
	if err := index.Forget(ctx, []entity.SessionRef{ref}); err != nil {
		t.Fatal(err)
	}
	if rows, err := index.Catalog(ctx, sources, 128); err != nil || len(rows) != 0 {
		t.Fatalf("confirmed delete remains in cached catalog: %v, %v", rows, err)
	}
	if totals, err := index.Stats(ctx, since, until); err != nil || len(totals) != 0 {
		t.Fatalf("confirmed delete remains in cached usage: %v, %v", totals, err)
	}
}
