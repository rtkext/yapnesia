package tui

import (
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

func TestFormatRelativeActivity(t *testing.T) {
	now := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	settings := entity.TableSettings{DateMode: entity.DateRelative, DateFormat: "2006-01-02"}
	for _, tc := range []struct {
		activity time.Time
		want     string
	}{
		{time.Time{}, "—"}, {now.Add(time.Hour), "now"}, {now.Add(-59 * time.Second), "now"},
		{now.Add(-time.Minute), "1m ago"}, {now.Add(-59 * time.Minute), "59m ago"},
		{now.Add(-2 * time.Hour), "2h ago"}, {now.Add(-72 * time.Hour), "3d ago"},
	} {
		if got := formatActivityTime(tc.activity, now, settings); got != tc.want {
			t.Errorf("format %v = %q; want %q", tc.activity, got, tc.want)
		}
	}
}
