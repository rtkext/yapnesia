package menubar

import (
	"testing"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

func testMark(source entity.SessionSource) string { return string(source) }

func window(percent float64) *entity.QuotaWindow {
	return &entity.QuotaWindow{RemainingPercent: &percent}
}

func TestQuotaWings(t *testing.T) {
	codex := usecases.DaemonProviderReading{Active: true, Source: "C", Quota: entity.QuotaSnapshot{FiveHour: window(80), Weekly: window(23)}}
	claude := usecases.DaemonProviderReading{Active: true, Source: "A", Quota: entity.QuotaSnapshot{FiveHour: window(47), Weekly: window(99)}}
	unknown := usecases.DaemonProviderReading{Active: true, Source: "K", Quota: entity.QuotaSnapshot{FiveHour: &entity.QuotaWindow{}}}
	weeklyOnly := usecases.DaemonProviderReading{Active: true, Source: "C", Quota: entity.QuotaSnapshot{Weekly: window(73)}}
	tied := usecases.DaemonProviderReading{Active: true, Source: "C", Quota: entity.QuotaSnapshot{FiveHour: window(39), Weekly: window(39)}}
	zero := usecases.DaemonProviderReading{Active: true, Source: "X", Quota: entity.QuotaSnapshot{FiveHour: window(0), Weekly: window(15)}}
	monthlyOnly := usecases.DaemonProviderReading{Active: true, Source: "C", Quota: entity.QuotaSnapshot{Monthly: window(10)}}
	kimi := usecases.DaemonProviderReading{Active: true, Source: "K", Quota: entity.QuotaSnapshot{FiveHour: window(75), Monthly: window(8)}}
	kimiWithoutMonthly := kimi
	kimiWithoutMonthly.Quota.Monthly = &entity.QuotaWindow{}
	kimiMonthlyExhausted := kimi
	kimiMonthlyExhausted.Quota.Monthly = window(0)
	kimiBothExhausted := kimiMonthlyExhausted
	kimiBothExhausted.Quota.FiveHour = window(0)
	tests := []struct {
		name     string
		statuses []usecases.DaemonProviderReading
		want     [2]quotaWing
	}{
		{"no known quota", []usecases.DaemonProviderReading{unknown}, [2]quotaWing{{mark: "K", period: "—", activityOnly: true}}},
		{"one known provider is left only", []usecases.DaemonProviderReading{{}, codex}, [2]quotaWing{{mark: "C", remaining: 23, period: "7d"}, {}}},
		{"two active of three use their tightest windows", []usecases.DaemonProviderReading{codex, claude, unknown}, [2]quotaWing{{mark: "C", remaining: 23, period: "7d"}, {mark: "A", remaining: 47, period: "5h"}}},
		{"monthly-only stays left", []usecases.DaemonProviderReading{monthlyOnly}, [2]quotaWing{{mark: "C", remaining: 10, period: "mo"}, {}}},
		{"five-hour takes priority over a nonexhausted monthly window", []usecases.DaemonProviderReading{codex, kimi}, [2]quotaWing{{mark: "C", remaining: 23, period: "7d"}, {mark: "K", remaining: 75, period: "5h"}}},
		{"exhausted monthly takes priority over an available five-hour window", []usecases.DaemonProviderReading{kimiMonthlyExhausted}, [2]quotaWing{{mark: "K", remaining: 0, period: "mo"}, {}}},
		{"exhausted monthly wins when both windows are exhausted", []usecases.DaemonProviderReading{kimiBothExhausted}, [2]quotaWing{{mark: "K", remaining: 0, period: "mo"}, {}}},
		{"unknown monthly does not override five-hour", []usecases.DaemonProviderReading{kimiWithoutMonthly}, [2]quotaWing{{mark: "K", remaining: 75, period: "5h"}, {}}},
		{"weekly-only stays left", []usecases.DaemonProviderReading{weeklyOnly}, [2]quotaWing{{mark: "C", remaining: 73, period: "7d"}, {}}},
		{"5h wins a tie", []usecases.DaemonProviderReading{tied}, [2]quotaWing{{mark: "C", remaining: 39, period: "5h"}, {}}},
		{"zero is a known exhausted quota", []usecases.DaemonProviderReading{zero, unknown}, [2]quotaWing{{mark: "X", remaining: 0, period: "5h"}, {mark: "K", period: "—", activityOnly: true}}},
		{"three active retain registration order", []usecases.DaemonProviderReading{codex, claude, zero}, [2]quotaWing{{mark: "C", remaining: 23, period: "7d"}, {mark: "A", remaining: 47, period: "5h"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := quotaWings(tc.statuses, nil, testMark); got != tc.want {
				t.Fatalf("wings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestQuotaOverviewPreservesKnownAndUnknownWindows(t *testing.T) {
	reset := time.Date(2026, 12, 3, 19, 20, 0, 0, time.Local)
	fiveHour := window(75)
	fiveHour.ResetsAt = reset
	statuses := []usecases.DaemonProviderReading{
		{Source: "C", Quota: entity.QuotaSnapshot{Weekly: window(42)}},
		{Active: true, Source: "K", Stale: true, Quota: entity.QuotaSnapshot{FiveHour: fiveHour, Monthly: window(0)}},
		{Active: true, Source: "A", Quota: entity.QuotaSnapshot{Weekly: window(63), Monthly: &entity.QuotaWindow{}}},
	}
	wings := quotaWings(statuses, nil, testMark)
	details := quotaOverview(statuses, time.Now(), testMark)
	if wings[0].mark != "K" || !wings[0].stale || wings[1].mark != "A" {
		t.Fatalf("unexpected visible providers: %+v", wings)
	}
	if len(details) != 3 || len(details[1].rows) != 2 || len(details[2].rows) != 2 {
		t.Fatalf("unexpected details: %+v", details)
	}
	five, monthly := details[1].rows[0], details[1].rows[1]
	weekly, unknown := details[2].rows[0], details[2].rows[1]
	if five.period != "5h" || five.remaining == nil || *five.remaining != 75 || five.reset != "resets Dec 03, 19:20" ||
		monthly.period != "mo" || monthly.remaining == nil || *monthly.remaining != 0 || monthly.reset != "reset unknown" ||
		weekly.period != "7d" || weekly.remaining == nil || *weekly.remaining != 63 ||
		unknown.period != "mo" || unknown.remaining != nil {
		t.Fatalf("details must preserve remaining quota, including zero and unknown values: %+v", details)
	}
}

func TestGroupedQuotaShowsEveryWindow(t *testing.T) {
	first := window(71)
	first.ResetsAt = time.Date(2026, 12, 3, 19, 20, 0, 0, time.Local)
	last := window(0)
	last.ResetsAt = time.Date(2026, 12, 10, 9, 15, 0, 0, time.Local)
	agent := usecases.DaemonProviderReading{Active: true, Source: "A", Quota: entity.QuotaSnapshot{Groups: []entity.QuotaGroup{
		{Name: "Gemini", Buckets: []entity.QuotaBucket{{Label: "5h", Window: first}, {Label: "7d", Window: &entity.QuotaWindow{}}}},
		{Name: "Claude", Buckets: []entity.QuotaBucket{{Label: "5h", Window: window(77)}, {Label: "7d", Window: last}}},
	}}}
	wings := quotaWings([]usecases.DaemonProviderReading{agent}, nil, testMark)
	details := quotaOverview([]usecases.DaemonProviderReading{agent}, time.Now(), testMark)[0].rows
	if wings[0] != (quotaWing{mark: "A", remaining: 0, period: "7d"}) {
		t.Fatalf("compact quota did not select the exhausted window: %+v", wings[0])
	}
	if len(details) != 4 {
		t.Fatalf("expected all four windows, got %+v", details[0])
	}
	want := []struct {
		group, period, reset string
		percent              float64
		known                bool
	}{
		{"Gemini", "5h", "resets Dec 03, 19:20", 71, true},
		{"", "7d", "reset unknown", 0, false},
		{"Claude", "5h", "reset unknown", 77, true},
		{"", "7d", "resets Dec 10, 09:15", 0, true},
	}
	for i, row := range details {
		expected := want[i]
		if row.group != expected.group || row.period != expected.period || row.reset != expected.reset ||
			(row.remaining != nil) != expected.known || (row.remaining != nil && *row.remaining != expected.percent) {
			t.Errorf("row %d = %+v, want %+v", i, row, expected)
		}
	}
}

func TestQuotaOverviewCarriesKnownResetCreditsForTheirProvider(t *testing.T) {
	sections := quotaOverview([]usecases.DaemonProviderReading{
		{Active: true, Source: "K", Quota: entity.QuotaSnapshot{Monthly: window(32)}},
		{Active: true, Source: "C", Quota: entity.QuotaSnapshot{Weekly: window(48), ResetCredits: &entity.QuotaResetCredits{Available: 0}}},
	}, time.Now(), testMark)
	if sections[0].resetCredits != "" || sections[1].resetCredits != "0 reset credits" {
		t.Fatalf("known zero reset credits should appear only for Codex: %+v", sections)
	}
}

func TestActivityOnlyAgentProvidesAnEntryPointWithoutAQuota(t *testing.T) {
	statuses := []usecases.DaemonProviderReading{{Active: true, Source: "O", ActivityOnly: true}}
	wings := quotaWings(statuses, nil, testMark)
	details := quotaOverview(statuses, time.Now(), testMark)
	if !wings[0].activityOnly || wings[0].mark != "O" || len(details) != 0 || wings[1] != (quotaWing{}) {
		t.Fatalf("activity-only badge must have no synthetic quota: %+v %+v", wings, details)
	}
	wings = quotaWings(append([]usecases.DaemonProviderReading{
		{Active: true, Source: "C", Quota: entity.QuotaSnapshot{Weekly: window(70)}},
		{Active: true, Source: "K", Quota: entity.QuotaSnapshot{FiveHour: window(88)}},
	}, statuses...), nil, testMark)
	if wings[0].mark != "C" || wings[1].mark != "K" {
		t.Fatalf("activity-only badge replaced an account quota: %+v", wings)
	}
}

func TestIdleWidgetKeepsLastKnownQuotaUntilActivityReturns(t *testing.T) {
	readings := []usecases.DaemonProviderReading{
		{Source: "unknown", Quota: entity.QuotaSnapshot{Weekly: &entity.QuotaWindow{}}},
		{Source: "C", Quota: entity.QuotaSnapshot{Weekly: window(0)}},
		{Source: "K", Quota: entity.QuotaSnapshot{Monthly: window(45)}},
		{Source: "O", ActivityOnly: true},
	}
	if got := quotaWings(readings[:1], nil, testMark); got != ([2]quotaWing{{period: "Idle", activityOnly: true}}) {
		t.Fatalf("idle without a known reading = %+v", got)
	}
	want := [2]quotaWing{
		{mark: "C", period: "7d", remaining: 0, stale: true},
		{mark: "K", period: "mo", remaining: 45, stale: true},
	}
	if got := quotaWings(readings, nil, testMark); got != want {
		t.Fatalf("idle did not keep known readings in source order: %+v", got)
	}
	readings[0].Active, readings[2].Active, readings[3].Active = true, true, true
	rates := map[entity.SessionSource]float64{"O": 300, "K": 150, "unknown": 100}
	if got := quotaWings(readings, rates, testMark); got != ([2]quotaWing{
		{mark: "O", period: "—", activityOnly: true}, {mark: "K", period: "mo", remaining: 45},
	}) {
		t.Fatalf("active rates should outrank cached quotas: %+v", got)
	}
}

func TestQuotaWingsOrderByRateThenRecentPrompt(t *testing.T) {
	now := time.Now()
	readings := []usecases.DaemonProviderReading{
		{Source: "C", Active: true, LastPromptAt: now.Add(-time.Minute), Quota: entity.QuotaSnapshot{Weekly: window(43)}},
		{Source: "K", Active: true, LastPromptAt: now, Quota: entity.QuotaSnapshot{FiveHour: window(97)}},
		{Source: "O", LastPromptAt: now.Add(time.Second), Quota: entity.QuotaSnapshot{Weekly: window(95)}},
	}
	tests := []struct {
		name  string
		rates map[entity.SessionSource]float64
		want  [2]string
	}{
		{"measured rate outranks the newer prompt", map[entity.SessionSource]float64{"C": 20, "K": 5}, [2]string{"C", "K"}},
		{"equal rates prefer the newer prompt", map[entity.SessionSource]float64{"C": 5, "K": 5}, [2]string{"K", "C"}},
		{"missing rates prefer the newer prompt, inactive never displaces either", nil, [2]string{"K", "C"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := quotaWings(readings, tc.rates, testMark)
			if marks := ([2]string{got[0].mark, got[1].mark}); marks != tc.want {
				t.Fatalf("order = %v, want %v", marks, tc.want)
			}
		})
	}
	readings[0].Active, readings[1].Active = false, false
	readings[2].LastPromptAt = time.Time{}
	if got := quotaWings(readings, nil, testMark); got[0].mark != "K" || got[1].mark != "C" || !got[0].stale {
		t.Fatalf("idle should show the most recently used known quotas first, marked historical: %+v", got)
	}
}
