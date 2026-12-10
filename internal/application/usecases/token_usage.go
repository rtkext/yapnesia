package usecases

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type TokenUsageUseCase struct {
	repositories []ports.TokenUsageRepository
}

func NewTokenUsageUseCase(repositories []ports.TokenUsageRepository) TokenUsageUseCase {
	return TokenUsageUseCase{repositories}
}

func (u TokenUsageUseCase) Load(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	totals := make(entity.TokenUsageTotals)
	var issues error
	for _, repository := range u.repositories {
		if err := ctx.Err(); err != nil {
			return totals, err
		}
		rows, err := repository.ReadTokenUsage(ctx, since, until)
		if err != nil {
			issues = errors.Join(issues, fmt.Errorf("%s: %w", repository.Source(), err))
		}
		for key, usage := range rows {
			if key.Project != "" {
				key.Project = filepath.Clean(key.Project)
			}
			totals.Add(key, usage)
		}
	}
	return totals, issues
}

type TokenUsageFilter struct {
	Agent   entity.SessionSource
	Model   *string
	Project *string
}

type TokenUsageGroup struct {
	Key    string
	Tokens int64
}

type TokenUsageSummary struct {
	Tokens             entity.TokenUsage
	ByAgent, ByProject []TokenUsageGroup
}

func SummarizeTokenUsage(rows entity.TokenUsageTotals, filter TokenUsageFilter) TokenUsageSummary {
	var summary TokenUsageSummary
	agents, projects := make(map[string]int64), make(map[string]int64)
	for key, count := range rows {
		if (filter.Agent != "" && key.Agent != filter.Agent) ||
			(filter.Model != nil && *filter.Model != key.Model) ||
			(filter.Project != nil && *filter.Project != key.Project) {
			continue
		}
		summary.Tokens.Add(count)
		agents[string(key.Agent)] += count.Total
		projects[key.Project] += count.Total
	}
	summary.ByAgent, summary.ByProject = sortedUsageGroups(agents), sortedUsageGroups(projects)
	return summary
}

func sortedUsageGroups(totals map[string]int64) []TokenUsageGroup {
	rows := make([]TokenUsageGroup, 0, len(totals))
	for key, tokens := range totals {
		rows = append(rows, TokenUsageGroup{Key: key, Tokens: tokens})
	}
	slices.SortFunc(rows, func(a, b TokenUsageGroup) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Key, b.Key))
	})
	return rows
}
