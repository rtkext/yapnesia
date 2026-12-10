package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	"github.com/charmbracelet/x/ansi"
)

func TestUsageTerminalLayoutAdaptsToNarrowWidths(t *testing.T) {
	now := time.Unix(1785585600, 0)
	left := 2.0
	accounts := []usageAccount{{
		name: "Antigravity",
		snapshot: entity.QuotaSnapshot{
			Groups: []entity.QuotaGroup{{
				Name: "Gemini Models",
				Buckets: []entity.QuotaBucket{{Label: "5h", Window: &entity.QuotaWindow{
					RemainingPercent: &left, ResetsAt: now.Add(86 * time.Minute),
				}}},
			}},
			Source: entity.QuotaCLI, ObservedAt: now,
		},
	}}
	for _, width := range []int{36, 82} {
		report := renderUsage(now, width, "OpenRouter account balance: $12.50", accounts)
		if !strings.Contains(report, "\x1b[") {
			t.Fatal("terminal report was not styled")
		}
		plain := ansi.Strip(report)
		for _, line := range strings.Split(plain, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
		for _, want := range []string{"$12.50", "Gemini Models", "█", "98% used", "resets in 1h 26m", "Source: CLI"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("width %d missing %q in:\n%s", width, want, plain)
			}
		}
		for _, line := range strings.Split(plain, "\n") {
			if strings.Contains(line, "98% used") && (strings.Contains(line, "resets in") != (width == 82)) {
				t.Fatalf("width %d: unexpected reset placement in %q", width, line)
			}
		}
	}
}

func TestUsagePrintsAllQuotaDetailsWithoutTerminalControls(t *testing.T) {
	left, zero := 75.0, 0.0
	observed := time.Now().Add(-time.Hour)
	readers := []ports.QuotaProvider{
		{Source: entity.SessionSourceCodex, Reader: quotaFixture(func(context.Context) (entity.QuotaSnapshot, error) {
			return entity.QuotaSnapshot{
				Weekly:       &entity.QuotaWindow{Duration: 7 * 24 * time.Hour, RemainingPercent: &left},
				ResetCredits: &entity.QuotaResetCredits{Available: 2},
				ObservedAt:   observed,
				Source:       entity.QuotaOAuth,
			}, nil
		})},
		{Source: entity.SessionSourceKimi, Reader: quotaFixture(func(context.Context) (entity.QuotaSnapshot, error) {
			return entity.QuotaSnapshot{
				Monthly:    &entity.QuotaWindow{RemainingPercent: &zero, ResetsAt: observed},
				ObservedAt: observed,
				Source:     entity.QuotaSessionLog,
			}, errors.New("fixture-private-response")
		})},
		{Source: entity.SessionSourceAntigravity, Reader: quotaFixture(func(context.Context) (entity.QuotaSnapshot, error) {
			return entity.QuotaSnapshot{Groups: []entity.QuotaGroup{{
				Name:    "\x1b[31mFixture group\x1b[0m",
				Buckets: []entity.QuotaBucket{{Label: "5h", Window: &entity.QuotaWindow{}}},
			}}, ObservedAt: observed, Source: entity.QuotaCLI}, nil
		})},
	}
	brands := agentBrands{Brands: []entity.AgentBrand{
		{Source: entity.SessionSourceCodex, Name: "Codex"},
		{Source: entity.SessionSourceKimi, Name: "Kimi Code"},
		{Source: entity.SessionSourceAntigravity, Name: "Antigravity"},
	}}
	var out bytes.Buffer
	if err := writeUsage(t.Context(), &out, readers, brands, usageFundsFixture{}); err != nil {
		t.Fatal(err)
	}
	report := out.String()
	last := 0
	for _, line := range []string{
		"Plan usage", "OpenRouter account balance: $12.50", "Codex quota",
		"7d  25% used  reset unknown", "2 reset credits", "Source: OAuth",
		"Kimi Code quota", "inactive", "Monthly  100% used  reset time passed",
		"Source: JSONL (historical)", "Antigravity quota", "Fixture group", "5h  unknown",
	} {
		at := strings.Index(report[last:], line)
		if at < 0 {
			t.Fatalf("missing or misplaced %q in:\n%s", line, report)
		}
		last += at + len(line)
	}
	if strings.ContainsAny(report, "\x1b\r") || strings.Contains(report, "fixture-private-response") {
		t.Fatal("usage must not print terminal controls or private adapter errors")
	}
}

type usageFundsFixture struct{}

func (usageFundsFixture) Kind() entity.OpenRouterKeyKind { return entity.OpenRouterManagementKey }
func (usageFundsFixture) Read(context.Context) (entity.OpenRouterFunds, error) {
	amount := 12.50
	return entity.OpenRouterFunds{RemainingUSD: &amount}, nil
}
