package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type statsRepo func(context.Context, time.Time, time.Time) (entity.TokenUsageTotals, error)

func (f statsRepo) Source() entity.SessionSource { return entity.SessionSourceCodex }

func (f statsRepo) ReadTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	return f(ctx, since, until)
}

func TestStatsCommandFiltersAndCancelsObsoletePeriods(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	deliver(t, m, enterCommand(m, "p"))
	var reads int
	var last context.Context
	m.stats.reader = usecases.NewTokenUsageUseCase([]ports.TokenUsageRepository{statsRepo(func(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
		reads++
		last = ctx
		switch days := int(until.Sub(since).Hours() / 24); {
		case days >= 29 && days <= 30:
			return entity.TokenUsageTotals{
				{Agent: entity.SessionSourceCodex, Model: "gpt-one", Project: "/a/services"}: {Total: 900, CacheableInput: 500, CachedInput: 400},
				{Agent: entity.SessionSourceKimi, Model: "kimi-one", Project: "/b/cluster"}:  {Total: 600},
			}, errors.New("unreadable journal")
		case days >= 89 && days <= 90:
			return entity.TokenUsageTotals{
				{Agent: entity.SessionSourceCodex, Model: "gpt-one", Project: "/a/services"}: {Total: 2800},
			}, nil
		default:
			return entity.TokenUsageTotals{
				{Agent: entity.SessionSourceCodex, Model: "gpt-one", Project: "/a/services"}: {Total: 700},
			}, nil
		}
	})})
	key := func(code rune, mod tea.KeyMod) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code, Mod: mod})
		return cmd
	}
	view := func(want ...string) {
		t.Helper()
		content := ansi.Strip(m.View().Content)
		for _, label := range want {
			if !strings.Contains(content, label) {
				t.Fatalf("missing %q in %s", label, content)
			}
		}
	}
	deliver(t, m, enterCommand(m, "stats"))
	view("Last 30 days", "Total tokens", "1.5K", "Cache hit rate", "80.0%", "Daily average", "Incomplete data", "USAGE BY AGENT", "USAGE BY PROJECT")
	content := ansi.Strip(m.View().Content)
	if strings.Contains(content, "unreadable journal") || !strings.Contains(content, "900 · 60.0%") || !strings.Contains(content, "600 · 40.0%") {
		t.Fatalf("dashboard must show usage shares and keep raw errors in Details: %s", content)
	}
	var filtersTogether, dailyAverage, agentBar, projectBar bool
	for line := range strings.SplitSeq(content, "\n") {
		if strings.Contains(line, "All models") && strings.Contains(line, "All agents") && strings.Contains(line, "All projects") {
			filtersTogether = true
		}
		if strings.Contains(line, "1.5K") && strings.Contains(line, "80.0%") && strings.Contains(line, "50") {
			dailyAverage = true
		}
		if strings.Contains(line, strings.Repeat("█", 90)) {
			agentBar = true
		}
		if strings.Contains(line, "services") && strings.Contains(line, "█░") && strings.Contains(line, "60.0%") {
			projectBar = true
		}
	}
	if !filtersTogether || !dailyAverage || !agentBar || !projectBar {
		t.Fatalf("wide dashboard must fit the filters, metrics and usage bars: %s", content)
	}
	key('i', 0)
	view("Data coverage", "unreadable journal")
	key(tea.KeyEscape, 0)
	view("SESSION STATISTICS", "Incomplete data")

	key(tea.KeyTab, 0)
	key(tea.KeyEnter, 0)
	m.Update(tea.PasteMsg{Content: "gpt"})
	if cmd := key(tea.KeyEnter, 0); cmd != nil || reads != 1 {
		t.Fatal("filtering by model should not read history again")
	}
	view("gpt-one", "900", "services")

	key(tea.KeyTab, 0)
	key(tea.KeyEnter, 0)
	m.Update(tea.PasteMsg{Content: "kimi"})
	key(tea.KeyEnter, 0)
	view("No matching usage")
	key(tea.KeyEnter, 0)
	key(tea.KeyUp, 0)
	key(tea.KeyEnter, 0)
	view("900")

	key(tea.KeyTab, tea.ModShift)
	key(tea.KeyTab, tea.ModShift)
	key(tea.KeyEnter, 0)
	key(tea.KeyUp, 0)
	seven := key(tea.KeyEnter, 0)
	if seven == nil {
		t.Fatal("expected a seven-day read")
	}
	stale := seven()
	old := last
	key(tea.KeyEnter, 0)
	key(tea.KeyDown, 0)
	key(tea.KeyDown, 0)
	ninety := key(tea.KeyEnter, 0)
	if old.Err() != context.Canceled {
		t.Fatal("previous read context still active")
	}
	m.Update(stale)
	view("90 days", "Loading usage")
	deliver(t, m, ninety)
	view("2.8K", "Cache hit rate", "—")
	m.Update(tea.WindowSizeMsg{Width: 28, Height: 9})
	if result := m.View().Content; strings.Count(result, "\n") != 8 {
		t.Fatalf("popup exceeds the terminal bounds: %q", result)
	}
	key(tea.KeyEnter, 0)
	key(tea.KeyEscape, 0)
	view("90 days")
	key(tea.KeyEscape, 0)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	view("sample-session", "Original body")
}

func TestStatsProjectRowsUseBasenamesAndSelectorDisambiguatesPaths(t *testing.T) {
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 28, Height: 9})
	m.stats.reader = usecases.NewTokenUsageUseCase([]ports.TokenUsageRepository{statsRepo(func(context.Context, time.Time, time.Time) (entity.TokenUsageTotals, error) {
		return entity.TokenUsageTotals{
			{Agent: entity.SessionSourceCodex, Project: "/Users/alex/repos/worktrees/first/services"}:  {Total: 10},
			{Agent: entity.SessionSourceCodex, Project: "/Users/alex/repos/worktrees/second/services"}: {Total: 20},
		}, nil
	})})
	load := enterCommand(m, "stats")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, load)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	summary := ansi.Strip(m.View().Content)
	if strings.Contains(summary, "first/services") || strings.Contains(summary, "second/services") ||
		strings.Count(summary, "services") != 2 || !strings.Contains(summary, "33.3%") || !strings.Contains(summary, "66.7%") {
		t.Fatalf("the breakdown should show only basenames without merging different projects: %s", summary)
	}
	m.Update(tea.WindowSizeMsg{Width: 28, Height: 9})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"first/services", "second/services", "╰"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker should fit and distinguish worktrees; missing %q in %s", want, view)
		}
	}
	m.Update(tea.PasteMsg{Content: "/worktrees/second"})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "second/services") || strings.Contains(view, "first/services") {
		t.Fatalf("search should still match full paths: %s", view)
	}
}

func TestStatsScrollKeepsControlsVisible(t *testing.T) {
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 12})
	m.stats.reader = usecases.NewTokenUsageUseCase([]ports.TokenUsageRepository{statsRepo(func(context.Context, time.Time, time.Time) (entity.TokenUsageTotals, error) {
		rows := make(entity.TokenUsageTotals)
		for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india"} {
			rows[entity.TokenUsageKey{Agent: entity.SessionSourceCodex, Project: "/work/" + name}] = entity.TokenUsage{Total: 100}
		}
		return rows, errors.New("skipped rollout")
	})})
	deliver(t, m, enterCommand(m, "stats"))
	for range 10 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	got := ansi.Strip(m.View().Content)
	for _, want := range []string{"SESSION STATISTICS", "30 days", "india", "11.1%", "Incomplete data", "i Details", "Esc"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q after scrolling: %s", want, got)
		}
	}
	for line := range strings.SplitSeq(got, "\n") {
		if ansi.StringWidth(line) > 42 {
			t.Fatalf("view overflows terminal: %q", line)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "All models") {
		t.Fatalf("focused filter missing in compact view: %s", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if got := ansi.Strip(m.View().Content); strings.Contains(got, "india") || !strings.Contains(got, "hotel") {
		t.Fatalf("scroll should respond immediately after a resize: %s", got)
	}
}
