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

type tokenUsageRepo struct {
	source entity.SessionSource
	rows   entity.TokenUsageTotals
	err    error
}

func (r tokenUsageRepo) Source() entity.SessionSource { return r.source }

func (r tokenUsageRepo) ReadTokenUsage(context.Context, time.Time, time.Time) (entity.TokenUsageTotals, error) {
	return r.rows, r.err
}

func TestTokenUsageCombinesFiltersAndKeepsPartialData(t *testing.T) {
	unreadable := errors.New("unreadable journal")
	codex, kimi := entity.SessionSourceCodex, entity.SessionSourceKimi
	const project, other = "/one/services", "/two/services"
	const model, differentModel = "m", "n"
	reader := NewTokenUsageUseCase([]ports.TokenUsageRepository{
		tokenUsageRepo{source: codex, rows: entity.TokenUsageTotals{
			{Agent: codex, Model: model, Project: project}:          {Total: 900, CacheableInput: 800, CachedInput: 720},
			{Agent: codex, Model: differentModel, Project: project}: {Total: 120, CacheableInput: 100, CachedInput: 20},
			{Agent: codex, Model: model, Project: other}:            {Total: 20},
		}},
		tokenUsageRepo{source: kimi, err: unreadable, rows: entity.TokenUsageTotals{
			{Agent: kimi, Model: model, Project: project}: {Total: 35},
		}},
	})
	rows, err := reader.Load(t.Context(), time.Time{}, time.Now())
	if !errors.Is(err, unreadable) {
		t.Fatalf("missing partial-load error: %v", err)
	}

	summary := SummarizeTokenUsage(rows, TokenUsageFilter{})
	wantTotal := entity.TokenUsage{Total: 1075, CacheableInput: 900, CachedInput: 740}
	wantAgents := []TokenUsageGroup{{Key: "codex", Tokens: 1040}, {Key: "kimi", Tokens: 35}}
	wantProjects := []TokenUsageGroup{{Key: project, Tokens: 1055}, {Key: other, Tokens: 20}}
	if summary.Tokens != wantTotal || !slices.Equal(summary.ByAgent, wantAgents) || !slices.Equal(summary.ByProject, wantProjects) {
		t.Fatalf("unfiltered summary = %+v", summary)
	}
	m, p := model, project
	summary = SummarizeTokenUsage(rows, TokenUsageFilter{Agent: codex, Model: &m, Project: &p})
	if summary.Tokens.Total != 900 || len(summary.ByAgent) != 1 || len(summary.ByProject) != 1 {
		t.Fatalf("combined filters returned %+v", summary)
	}
}
