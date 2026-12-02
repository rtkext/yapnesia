package menubar

import (
	"context"
	"errors"
	"testing"
	"time"

	"ass/internal/domain/entity"
)

func window(percent float64) *entity.QuotaWindow {
	return &entity.QuotaWindow{RemainingPercent: &percent}
}

func TestQuotaWings(t *testing.T) {
	codex := providerStatus{name: "C", snapshot: entity.QuotaSnapshot{FiveHour: window(80), Weekly: window(23)}}
	claude := providerStatus{name: "A", snapshot: entity.QuotaSnapshot{FiveHour: window(47), Weekly: window(99)}}
	unknown := providerStatus{name: "K", snapshot: entity.QuotaSnapshot{FiveHour: &entity.QuotaWindow{}}}
	weeklyOnly := providerStatus{name: "C", snapshot: entity.QuotaSnapshot{Weekly: window(73)}}
	tied := providerStatus{name: "C", snapshot: entity.QuotaSnapshot{FiveHour: window(39), Weekly: window(39)}}
	zero := providerStatus{name: "X", snapshot: entity.QuotaSnapshot{FiveHour: window(0), Weekly: window(15)}}
	tests := []struct {
		name     string
		statuses []providerStatus
		want     [2]string
	}{
		{"no known quota", []providerStatus{unknown}, [2]string{}},
		{"one known provider is left only", []providerStatus{unknown, codex}, [2]string{"[C] 23% 7d", ""}},
		{"two active of three use their tightest windows", []providerStatus{codex, unknown, claude}, [2]string{"[C] 23% 7d", "5h 47% [A]"}},
		{"weekly-only stays left", []providerStatus{weeklyOnly}, [2]string{"[C] 73% 7d", ""}},
		{"5h wins a tie", []providerStatus{tied}, [2]string{"[C] 39% 5h", ""}},
		{"zero is a known exhausted quota", []providerStatus{zero, unknown}, [2]string{"[X] 0% 5h", ""}},
		{"three active retain registration order", []providerStatus{codex, claude, zero}, [2]string{"[C] 23% 7d", "5h 47% [A]"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := quotaWings(tc.statuses); got != tc.want {
				t.Fatalf("wings = %q, want %q", got, tc.want)
			}
		})
	}
}

type quotaRead func(context.Context) (entity.QuotaSnapshot, error)

func (read quotaRead) Execute(ctx context.Context) (entity.QuotaSnapshot, error) { return read(ctx) }

func TestRefreshKeepsNewerReadingOnFailureAndClearsMissingWindowOnSuccess(t *testing.T) {
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	statuses := []providerStatus{{name: "C"}}
	tests := []struct {
		snapshot entity.QuotaSnapshot
		err      error
		want     string
	}{
		{entity.QuotaSnapshot{Weekly: window(80), ObservedAt: now.Add(-time.Hour), Source: entity.QuotaSessionLog}, errors.New("offline"), "[C] 80% 7d*"},
		{entity.QuotaSnapshot{FiveHour: window(12), Weekly: window(73), ObservedAt: now}, nil, "[C] 12% 5h"},
		{entity.QuotaSnapshot{Weekly: window(99), ObservedAt: now.Add(-time.Hour), Source: entity.QuotaSessionLog}, errors.New("offline"), "[C] 12% 5h*"},
		{entity.QuotaSnapshot{Weekly: window(73), ObservedAt: now.Add(time.Minute)}, nil, "[C] 73% 7d"},
	}
	for _, tc := range tests {
		read := quotaRead(func(context.Context) (entity.QuotaSnapshot, error) { return tc.snapshot, tc.err })
		refreshQuotas(t.Context(), []Provider{{Name: "C", Reader: read}}, statuses)
		if got := quotaWings(statuses); got != [2]string{tc.want, ""} {
			t.Fatalf("wings = %q, want left %q and no right wing", got, tc.want)
		}
	}
}
