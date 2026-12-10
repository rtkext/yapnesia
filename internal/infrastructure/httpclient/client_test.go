package httpclient

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	date := now.Add(12 * time.Minute).Format(http.TimeFormat)
	for _, tc := range []struct {
		name, header string
		minimum      time.Duration
		trimSeconds  bool
		want         time.Duration
	}{
		{"missing uses five-minute floor", "", 5 * time.Minute, true, 5 * time.Minute},
		{"zero uses one-minute floor", "0", time.Minute, false, time.Minute},
		{"short numeric", "120", 5 * time.Minute, true, 5 * time.Minute},
		{"long numeric", "120", time.Minute, true, 2 * time.Minute},
		{"trim numeric", " 600 ", time.Minute, true, 10 * time.Minute},
		{"strict numeric", " 600 ", time.Minute, false, time.Minute},
		{"overflow is invalid", "2147483648", time.Minute, true, time.Minute},
		{"later date", date, 5 * time.Minute, true, 12 * time.Minute},
		{"date whitespace is not normalized", " " + date, time.Minute, true, time.Minute},
		{"past date", now.Add(-time.Hour).Format(http.TimeFormat), time.Minute, false, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, want := RetryAfter(tc.header, now, tc.minimum, tc.trimSeconds), now.Add(tc.want)
			if !got.Equal(want) {
				t.Fatalf("retry deadline = %s; want %s", got, want)
			}
		})
	}
}
