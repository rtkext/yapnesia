package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type readQuotaFunc func(context.Context) (entity.QuotaSnapshot, error)

func (f readQuotaFunc) Read(ctx context.Context) (entity.QuotaSnapshot, error) { return f(ctx) }

func registerQuota(m *model, source entity.SessionSource, read readQuotaFunc) {
	m.quota.providers = append(m.quota.providers, ports.QuotaProvider{Source: source, Reader: read})
}

func TestQuotaCommandRefreshesOnlyWhileOpenAndKeepsLastReading(t *testing.T) {
	first := row("first")
	m := testModel(t, transcript(first, "assistant", "Selected transcript"))
	loadInitialSession(t, m)
	calls := 0
	registerQuota(m, entity.SessionSourceCodex, func(context.Context) (entity.QuotaSnapshot, error) {
		calls++
		if calls > 1 {
			return entity.QuotaSnapshot{}, errors.New("offline")
		}
		percent := 0.0
		return entity.QuotaSnapshot{
			ObservedAt: time.Now(), Source: entity.QuotaAppServer,
			Weekly: &entity.QuotaWindow{Duration: 7 * 24 * time.Hour, RemainingPercent: &percent},
		}, nil
	})
	view := func() string { return ansi.Strip(m.View().Content) }
	firstRead := enterCommand(m, "usage")
	if got := view(); !strings.Contains(got, "Codex quota") || !strings.Contains(got, "Selected transcript") || !strings.Contains(got, "╭") {
		t.Fatalf("quota should show a framed popup over the session browser: %q", got)
	}
	timer := deliver(t, m, firstRead)
	if got := view(); calls != 1 || timer == nil || strings.Contains(got, "5h") ||
		!strings.Contains(got, "100% used") || !strings.Contains(got, "App Server") || strings.Contains(got, "inactive") {
		t.Fatalf("wrong first quota reading: calls=%d view=%q", calls, got)
	}

	tick := quotaTick{id: m.quota.id}
	refreshKey := tea.KeyPressMsg{Code: 'r', Text: "r"}
	_, refresh := m.Update(refreshKey)
	if got := view(); refresh == nil || !strings.Contains(got, "100% used") || !strings.Contains(got, "Checking") {
		t.Fatalf("r should start a refresh while showing the last reading: %q", got)
	}
	if _, cmd := m.Update(refreshKey); cmd != nil {
		t.Fatal("r should not start a parallel read while a refresh is pending")
	}
	timer = deliver(t, m, refresh)
	got := view()
	var inactiveAtRight bool
	for line := range strings.SplitSeq(got, "\n") {
		if _, afterTitle, ok := strings.Cut(line, "Codex quota"); ok {
			header, _, _ := strings.Cut(afterTitle, "│")
			inactiveAtRight = strings.HasSuffix(header, "inactive ")
			break
		}
	}
	if calls != 2 || timer == nil || !strings.Contains(got, "100% used") || !inactiveAtRight ||
		strings.Contains(got, "offline") || strings.Contains(got, "Live refresh unavailable:") {
		t.Fatalf("refresh failure should report inactive at the right and keep the prior reading: %q", got)
	}
	if _, cmd := m.Update(tick); cmd != nil {
		t.Fatal("the old automatic tick should be invalidated by a manual refresh")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if timer() != nil {
		t.Fatal("Esc did not cancel the pending timer")
	}
	_, cmd := m.Update(tick)
	if got := view(); cmd != nil || calls != 2 || !strings.Contains(got, "Selected transcript") || strings.Contains(got, "Codex quota") {
		t.Fatalf("closed quota should not keep polling or replace the selection: %q", got)
	}
	if _, cmd := m.Update(refreshKey); cmd != nil {
		t.Fatal("r should not read quotas outside the popup")
	}
}

func TestQuotaViewShowsBothProviders(t *testing.T) {
	m := testModel(t)
	read := func(p float64) readQuotaFunc {
		return func(context.Context) (entity.QuotaSnapshot, error) {
			return entity.QuotaSnapshot{Weekly: &entity.QuotaWindow{RemainingPercent: &p, ResetsAt: time.Now().Add(72 * time.Hour)}}, nil
		}
	}
	registerQuota(m, entity.SessionSourceCodex, read(70))
	registerQuota(m, entity.SessionSourceKimi, func(context.Context) (entity.QuotaSnapshot, error) {
		p := 25.0
		return entity.QuotaSnapshot{Monthly: &entity.QuotaWindow{RemainingPercent: &p}}, nil
	})
	deliver(t, m, enterCommand(m, "usage"))
	for _, size := range []tea.WindowSizeMsg{{Width: 120, Height: 24}, {Width: 48, Height: 16}} {
		m.Update(size)
		got := ansi.Strip(m.View().Content)
		for _, want := range []string{"Codex quota", "Kimi Code quota", "30% used", "75% used", "resets in", "r refresh"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q at width %d in %s", want, size.Width, got)
			}
		}
		for line := range strings.SplitSeq(got, "\n") {
			if ansi.StringWidth(line) > size.Width {
				t.Fatalf("popup exceeded width %d: %s", size.Width, line)
			}
			fill, track := strings.Count(line, "█"), strings.Count(line, "░")
			if (strings.Contains(line, "30% used") && !(0 < fill && fill < track)) ||
				(strings.Contains(line, "75% used") && !(0 < track && track < fill)) {
				t.Fatalf("incorrect proportion for progress bar: %s", line)
			}
		}
	}
}

func TestQuotaRefreshReplacesPaidWindowsWithFreeMonth(t *testing.T) {
	m := testModel(t)
	paid := true
	registerQuota(m, entity.SessionSourceCodex, func(context.Context) (entity.QuotaSnapshot, error) {
		p := 60.0
		q := entity.QuotaSnapshot{ObservedAt: time.Now()}
		if paid {
			q.FiveHour = &entity.QuotaWindow{RemainingPercent: &p}
			q.Weekly = &entity.QuotaWindow{RemainingPercent: &p}
		} else {
			q.Monthly = &entity.QuotaWindow{RemainingPercent: &p}
		}
		return q, nil
	})
	deliver(t, m, enterCommand(m, "usage"))
	paid = false
	_, cmd := m.Update(quotaTick{id: m.quota.id})
	deliver(t, m, cmd)
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "Monthly") || !strings.Contains(got, "40% used") || strings.Contains(got, "5h") || strings.Contains(got, "7d") {
		t.Fatalf("stale paid windows after newest observation: %q", got)
	}
}

func TestQuotaWidgetPollsActiveAgentsAndUsesRightStatusBar(t *testing.T) {
	m := testModel(t)
	m.brands = map[entity.SessionSource]entity.AgentBrand{
		entity.SessionSourceCodex: {Mark: "C", Color: "#58A6FF"},
		entity.SessionSourceKimi:  {Mark: "K", Color: "#C4A7FF"},
	}
	codexActive := true
	m.quota.active = func(_ context.Context, source entity.SessionSource) bool {
		return (source == entity.SessionSourceCodex) == codexActive
	}
	window := func(p float64) *entity.QuotaWindow { return &entity.QuotaWindow{RemainingPercent: &p} }
	codexCalls, kimiCalls := 0, 0
	registerQuota(m, entity.SessionSourceCodex, func(context.Context) (entity.QuotaSnapshot, error) {
		codexCalls++
		return entity.QuotaSnapshot{FiveHour: window(80), Weekly: window(21)}, nil
	})
	registerQuota(m, entity.SessionSourceKimi, func(context.Context) (entity.QuotaSnapshot, error) {
		kimiCalls++
		return entity.QuotaSnapshot{FiveHour: window(4), Monthly: window(52), Source: entity.QuotaSessionLog}, nil
	})
	footer := func() string {
		view := ansi.Strip(m.View().Content)
		return view[strings.LastIndexByte(view, '\n')+1:]
	}
	toggle := func(value string) tea.Cmd {
		enterCommand(m, "config")
		moveDownSettings(m, 3)
		pressSettingKey(m, tea.KeyEnter)
		editSetting(m, value)
		cmd := pressSettingKey(m, tea.KeyEnter)
		pressSettingKey(m, tea.KeyEscape)
		return cmd
	}
	deliver(t, m, toggle("true"))
	if got := footer(); ansi.StringWidth(got) != m.width || !strings.HasSuffix(strings.TrimRight(got, " "), "C 7d 21%") || codexCalls != 1 || kimiCalls != 0 {
		t.Fatalf("expected only Codex's tightest limit on the right, got %q; calls=%d/%d", got, codexCalls, kimiCalls)
	}
	assertQuotaFooterColor(t, m, footer(), "C 7d", "#58A6FF")
	assertQuotaFooterColor(t, m, footer(), "21%", "214")
	// Opening during a widget read queues the full refresh rather than starting in parallel.
	_, pending := m.Update(quotaTick{id: m.quota.id})
	if cmd := enterCommand(m, "usage"); cmd != nil {
		t.Fatal("opening quota during a widget read started a parallel read")
	}
	full := deliver(t, m, pending)
	timer := deliver(t, m, full)
	if codexCalls != 3 || kimiCalls != 1 || timer == nil {
		t.Fatalf("popup should refresh both providers, got calls=%d/%d", codexCalls, kimiCalls)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	codexActive = false
	_, refresh := m.Update(quotaTick{id: m.quota.id})
	timer = deliver(t, m, refresh)
	if got := footer(); strings.Contains(got, "C 7d") || !strings.HasSuffix(strings.TrimRight(got, " "), "K 5h 4%*") || codexCalls != 3 || kimiCalls != 2 {
		t.Fatalf("expected just Kimi's five-hour limit and a stale marker, got %q; calls=%d/%d", got, codexCalls, kimiCalls)
	}
	assertQuotaFooterColor(t, m, footer(), "K 5h", "#C4A7FF")
	assertQuotaFooterColor(t, m, footer(), "4%*", "203")
	toggle("false")
	if got := footer(); strings.Contains(got, "K 5h") || timer == nil || timer() != nil {
		t.Fatalf("disabling the widget should hide it and cancel polling: %q", got)
	}
}

func assertQuotaFooterColor(t *testing.T, m *model, footer, mark, want string) {
	t.Helper()
	x := ansi.StringWidth(footer[:strings.Index(footer, mark)])
	canvas := lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewLayer(m.View().Content))
	cell := canvas.CellAt(x, m.height-1)
	got := cell.Style.Fg
	if got == nil {
		t.Fatalf("%q mark is uncolored", cell.Content)
	}
	r, g, b, _ := got.RGBA()
	wr, wg, wb, _ := lipgloss.Color(want).RGBA()
	if r != wr || g != wg || b != wb {
		t.Fatalf("%q mark color = %v, want %s", cell.Content, got, want)
	}
}

func TestQuotaPopupShowsCodexResetCreditsSeparatelyFromWindowResets(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	expiry := time.Date(2099, 12, 13, 1, 38, 0, 0, time.Local)
	remaining := 78.0
	registerQuota(m, entity.SessionSourceCodex, func(context.Context) (entity.QuotaSnapshot, error) {
		return entity.QuotaSnapshot{
			Weekly:       &entity.QuotaWindow{RemainingPercent: &remaining},
			ResetCredits: &entity.QuotaResetCredits{Available: 2, NextExpiresAt: expiry},
		}, nil
	})
	deliver(t, m, enterCommand(m, "usage"))
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "2 reset credits · next expires Dec 13, 01:38") || !strings.Contains(got, "22% used") {
		t.Fatalf("quota should show reset credits and the regular quota window: %q", got)
	}
}

type readKeyBudgetFunc func(context.Context) (entity.OpenRouterFunds, error)

func (f readKeyBudgetFunc) Kind() entity.OpenRouterKeyKind { return entity.OpenRouterAPIKey }
func (f readKeyBudgetFunc) Read(ctx context.Context) (entity.OpenRouterFunds, error) {
	return f(ctx)
}

type accountFundsFixture func(context.Context) (entity.OpenRouterFunds, error)

func (f accountFundsFixture) Kind() entity.OpenRouterKeyKind { return entity.OpenRouterManagementKey }
func (f accountFundsFixture) Read(ctx context.Context) (entity.OpenRouterFunds, error) {
	return f(ctx)
}

func TestQuotaPopupShowsOpenRouterKeyBudgetAndLastReading(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	calls := 0
	m.quota.fundsReader = readKeyBudgetFunc(func(context.Context) (entity.OpenRouterFunds, error) {
		calls++
		switch calls {
		case 1:
			zero := 0.0
			return entity.OpenRouterFunds{RemainingUSD: &zero, ResetPeriod: "monthly"}, nil
		case 2:
			return entity.OpenRouterFunds{}, errors.New("fake sensitive response")
		default:
			return entity.OpenRouterFunds{}, nil
		}
	})
	deliver(t, m, enterCommand(m, "usage"))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "OpenRouter key budget: $0.00 left · monthly reset") {
		t.Fatalf("known zero budget is missing: %q", got)
	}
	for _, want := range []string{"OpenRouter key budget: $0.00 left · monthly reset · last reading", "OpenRouter key budget: no limit configured"} {
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
		deliver(t, m, cmd)
		got := ansi.Strip(m.View().Content)
		if !strings.Contains(got, want) || strings.Contains(got, "fake sensitive response") {
			t.Fatalf("missing %q or showing remote error: %q", want, got)
		}
	}
}

func TestQuotaPopupShowsAccountZeroAndStaleWithoutKeyBudgetDetails(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	calls := 0
	m.quota.fundsReader = accountFundsFixture(func(context.Context) (entity.OpenRouterFunds, error) {
		calls++
		if calls == 2 {
			zero := 0.0
			return entity.OpenRouterFunds{RemainingUSD: &zero}, nil
		}
		return entity.OpenRouterFunds{}, errors.New("fake sensitive response")
	})
	deliver(t, m, enterCommand(m, "usage"))
	assertKeySettingsView(t, m, "OpenRouter account balance: inactive", "fake sensitive response")
	deliver(t, m, pressSettingKey(m, 'r'))
	assertKeySettingsView(t, m, "OpenRouter account balance: $0.00", "no limit configured")
	deliver(t, m, pressSettingKey(m, 'r'))
	assertKeySettingsView(t, m, "OpenRouter account balance: $0.00 · last reading", "key budget")
}

func TestAntigravityCLIQuotaShowsGroupsAndPollsWidgetOnlyWhenActive(t *testing.T) {
	m := testModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m.settings.table.QuotaWidget = true
	m.brands = map[entity.SessionSource]entity.AgentBrand{
		entity.SessionSourceAntigravity: {Name: "Antigravity", Mark: "A", Color: "#8AB4F8"},
	}
	active, reads := false, 0
	m.quota.active = func(_ context.Context, source entity.SessionSource) bool {
		if source == entity.SessionSourceAntigravityCLI {
			t.Error("CLI must not get a second independent activity check")
		}
		return active && source == entity.SessionSourceAntigravity
	}
	bucket := func(label string, remaining float64) entity.QuotaBucket {
		return entity.QuotaBucket{Label: label, Window: &entity.QuotaWindow{RemainingPercent: &remaining}}
	}
	registerQuota(m, entity.SessionSourceAntigravity, func(context.Context) (entity.QuotaSnapshot, error) {
		reads++
		return entity.QuotaSnapshot{ObservedAt: time.Now(), Source: entity.QuotaCLI, Groups: []entity.QuotaGroup{
			{Name: "Gemini Models", Buckets: []entity.QuotaBucket{bucket("5h", 82), bucket("7d", 51)}},
			{Name: "Claude and GPT models", Buckets: []entity.QuotaBucket{bucket("5h", 46), bucket("7d", 12)}},
		}}, nil
	})
	view := func() string { return ansi.Strip(m.View().Content) }
	deliver(t, m, m.syncQuotaWidget())
	if reads != 0 || strings.Contains(view(), "A 7d 12%") {
		t.Fatal("the widget must not read or display an inactive Antigravity CLI account")
	}

	deliver(t, m, enterCommand(m, "usage"))
	for _, want := range []string{"Antigravity quota", "Gemini Models", "Claude and GPT models", "18% used", "49% used", "54% used", "88% used"} {
		if got := view(); !strings.Contains(got, want) {
			t.Fatalf("grouped quota is missing %q in %q", want, got)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 12})
	if got := view(); strings.Contains(got, "88% used") {
		t.Fatal("fixture is not tall enough to exercise popup scrolling")
	}
	for range 15 {
		m.Update(tea.KeyPressMsg{Code: 'j'})
	}
	if got := view(); !strings.Contains(got, "88% used") || !strings.Contains(got, "r refresh") {
		t.Fatalf("scrolling must reach the final group without hiding refresh: %q", got)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	active = true
	_, tick := m.Update(quotaTick{id: m.quota.id})
	deliver(t, m, tick)
	if got := view(); reads != 2 || !strings.Contains(got, "A 7d 12%") {
		t.Fatalf("the active widget must show the tightest received bucket; reads=%d, view=%q", reads, got)
	}
}

func TestQuotaPopupUsesTheRegisteredProviderAndBrand(t *testing.T) {
	source := entity.SessionSource("other-quota")
	m := testModel(t)
	m.brands[source] = entity.AgentBrand{Source: source, Name: "Fixture"}
	m.quota.providers = []ports.QuotaProvider{{Source: source, Reader: readQuotaFunc(func(context.Context) (entity.QuotaSnapshot, error) {
		left := 37.0
		return entity.QuotaSnapshot{ObservedAt: time.Now(), Weekly: &entity.QuotaWindow{RemainingPercent: &left}}, nil
	})}}
	deliver(t, m, enterCommand(m, "usage"))
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "Fixture quota") || !strings.Contains(got, "63% used") || strings.Contains(got, "Codex quota") {
		t.Fatalf("expected only the registered fixture provider: %q", got)
	}
}
