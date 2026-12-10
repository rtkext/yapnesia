package cli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"yapnesia/internal/application"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint"
	"yapnesia/internal/infrastructure"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
)

// baseModules returns common modules for all app types
func baseModules() fx.Option {
	return fx.Options(
		infrastructure.Module,
		application.Module,
		fx.WithLogger(func(logger *zap.Logger) fxevent.Logger {
			return &fxevent.ZapLogger{Logger: logger}
		}),
	)
}

// NewApp creates a full FX application
func NewApp(options ...fx.Option) *fx.App {
	return fx.New(
		baseModules(),
		entrypoint.Module,
		fx.Options(options...),
	)
}

type quotaAdapters struct {
	fx.In
	Providers []ports.QuotaProvider             `group:"quota_providers"`
	Activity  []ports.SessionActivityRepository `group:"session_repositories"`
}

func (q quotaAdapters) readers() ([]ports.QuotaProvider, error) {
	providers := slices.Clone(q.Providers)
	seen := make(map[entity.SessionSource]bool, len(providers))
	for _, provider := range providers {
		if provider.Source == "" || provider.Reader == nil || seen[provider.Source] {
			return nil, fmt.Errorf("invalid or duplicate quota provider %q", provider.Source)
		}
		seen[provider.Source] = true
	}
	slices.SortFunc(providers, func(a, b ports.QuotaProvider) int { return compareSources(a.Source, b.Source) })
	return providers, nil
}

func (q quotaAdapters) daemonProviders(registered []ports.QuotaProvider) []ports.QuotaProvider {
	providers := slices.Clone(registered)
	account := make(map[entity.SessionSource]bool, len(registered))
	for _, provider := range registered {
		account[provider.Source] = true
	}
	onlyActivity := make(map[entity.SessionSource]struct{})
	for _, repository := range q.Activity {
		if source := repository.Source(); source != "" && !account[source] {
			onlyActivity[source] = struct{}{}
		}
	}
	for _, source := range slices.SortedFunc(maps.Keys(onlyActivity), compareSources) {
		providers = append(providers, ports.QuotaProvider{Source: source})
	}
	return providers
}

type agentBrands struct {
	fx.In
	Brands []entity.AgentBrand `group:"agent_brands"`
}

func (brands agentBrands) forSource(source entity.SessionSource) entity.AgentBrand {
	for _, brand := range brands.Brands {
		if brand.Source == source {
			return brand
		}
	}
	return entity.AgentBrand{Source: source, Name: string(source), Mark: string(source)}
}

var providerOrder = [...]entity.SessionSource{
	entity.SessionSourceCodex, entity.SessionSourceKimi, entity.SessionSourceOpenCode,
	entity.SessionSourceAntigravity, entity.SessionSourceAntigravityCLI,
}

func compareSources(a, b entity.SessionSource) int {
	position := func(source entity.SessionSource) int {
		if i := slices.Index(providerOrder[:], source); i >= 0 {
			return i
		}
		return len(providerOrder)
	}
	return cmp.Or(cmp.Compare(position(a), position(b)), cmp.Compare(a, b))
}

type historyAdapters struct {
	fx.In
	Repositories []ports.SessionRepository `group:"session_repositories"`
}

func catalogSources(repositories []ports.SessionRepository) []entity.SessionSource {
	sources := make(map[entity.SessionSource]struct{}, len(repositories))
	for _, repository := range repositories {
		if source := repository.Source(); source != "" {
			sources[source] = struct{}{}
		}
	}
	return slices.SortedFunc(maps.Keys(sources), compareSources)
}
