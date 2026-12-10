package cli

import (
	"context"
	"slices"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

type sourceOnly struct {
	ports.SessionRepository
	source entity.SessionSource
}

func (r sourceOnly) Source() entity.SessionSource { return r.source }

func TestCatalogSourcesHaveStableOrderAndNoDuplicates(t *testing.T) {
	sources := []ports.SessionRepository{
		sourceOnly{source: "z-source"},
		sourceOnly{source: entity.SessionSourceAntigravityCLI},
		sourceOnly{source: entity.SessionSourceCodex},
		sourceOnly{source: "a-source"},
		sourceOnly{source: entity.SessionSourceCodex},
		sourceOnly{source: entity.SessionSourceOpenCode},
		sourceOnly{},
	}
	want := []entity.SessionSource{entity.SessionSourceCodex, entity.SessionSourceOpenCode, entity.SessionSourceAntigravityCLI, "a-source", "z-source"}
	for range 2 {
		if got := catalogSources(sources); !slices.Equal(got, want) {
			t.Fatalf("catalog sources = %v; want %v", got, want)
		}
		slices.Reverse(sources)
	}
}

type quotaFixture func(context.Context) (entity.QuotaSnapshot, error)

func (f quotaFixture) Read(ctx context.Context) (entity.QuotaSnapshot, error) { return f(ctx) }

func TestOneQuotaRegistrationFeedsTUIAndMenubar(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	source := entity.SessionSource("extra-quota")
	calls := 0
	reader := quotaFixture(func(context.Context) (entity.QuotaSnapshot, error) {
		calls++
		return entity.QuotaSnapshot{}, nil
	})
	var adapters quotaAdapters
	app := NewApp(fx.NopLogger, fx.Provide(fx.Annotate(func() ports.QuotaProvider {
		return ports.QuotaProvider{Source: source, Reader: reader}
	}, fx.ResultTags(`group:"quota_providers"`))), fx.Populate(&adapters))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	registered, err := adapters.readers()
	if err != nil {
		t.Fatal(err)
	}
	tuiShares := 0
	for _, provider := range registered {
		if provider.Source == source {
			tuiShares++
			if _, err := provider.Reader.Read(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	menuShares, antigravity, activityOnly := 0, 0, 0
	for _, provider := range adapters.daemonProviders(registered) {
		switch provider.Source {
		case source:
			menuShares++
			if _, err := provider.Reader.Read(t.Context()); err != nil {
				t.Fatal(err)
			}
		case entity.SessionSourceAntigravity:
			if provider.Reader != nil {
				antigravity++
			}
		case entity.SessionSourceAntigravityCLI:
			t.Fatal("Antigravity CLI must not get a separate account quota")
		case entity.SessionSourceOpenCode:
			if provider.Reader == nil {
				activityOnly++
			}
		}
	}
	if tuiShares != 1 || menuShares != 1 || calls != 2 || antigravity != 1 || activityOnly != 1 {
		t.Fatalf("TUI = %d, menu = %d, fixture calls = %d, Antigravity = %d, OpenCode activity = %d", tuiShares, menuShares, calls, antigravity, activityOnly)
	}
}
