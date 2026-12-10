package quotaview

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"

	"charm.land/lipgloss/v2"
)

type AccountRow struct {
	Text   string
	Window *entity.QuotaWindow
}

// AccountRows supplies the same quota details to the popup and one-shot report.
func AccountRows(snapshot entity.QuotaSnapshot, inactive bool, now time.Time) []AccountRow {
	var rows []AccountRow
	addWindows := func(buckets []entity.QuotaBucket) {
		for _, bucket := range buckets {
			if bucket.Window != nil {
				rows = append(rows, AccountRow{Text: bucket.Label, Window: bucket.Window})
			}
		}
	}
	windows := snapshot.Windows()
	addWindows(windows[:])
	for _, group := range snapshot.Groups {
		rows = append(rows, AccountRow{Text: group.Name})
		addWindows(group.Buckets)
	}
	if !inactive {
		if credits := ResetCreditsLine(snapshot.ResetCredits, now); credits != "" {
			rows = append(rows, AccountRow{Text: credits})
		}
	}
	if snapshot.Available() {
		source := string(snapshot.Source)
		if snapshot.Source == entity.QuotaSessionLog {
			source += " (historical)"
		} else if inactive {
			source += " (last reading)"
		}
		rows = append(rows, AccountRow{Text: fmt.Sprintf("Source: %s · observed %s", source, snapshot.ObservedAt.Local().Format("Jan 02 15:04"))})
	}
	return rows
}

type WindowText struct {
	Label, Usage, Reset string
	Used                float64
}

// ProgressColors highlights quota windows nearing exhaustion.
func ProgressColors(used float64) (fill, track color.Color) {
	switch {
	case used >= 85:
		return lipgloss.Color("203"), lipgloss.Color("52")
	case used >= 50:
		return lipgloss.Color("214"), lipgloss.Color("58")
	default:
		return lipgloss.Color("42"), lipgloss.Color("22")
	}
}

func FormatWindow(label string, window *entity.QuotaWindow, now time.Time) WindowText {
	text := WindowText{Label: label, Usage: "unknown", Reset: "reset unknown"}
	if label == "mo" {
		text.Label = "Monthly"
	} else if window.Duration > 0 {
		text.Label = duration(window.Duration)
	}
	if remaining := window.RemainingPercent; remaining != nil {
		text.Used = max(0, min(100, 100-*remaining))
		text.Usage = fmt.Sprintf("%.0f%% used", text.Used)
	}
	if !window.ResetsAt.IsZero() {
		text.Reset = "reset time passed"
		if window.ResetsAt.After(now) {
			text.Reset = "resets in " + duration(window.ResetsAt.Sub(now).Round(time.Minute))
		}
	}
	return text
}

func duration(d time.Duration) string {
	minutes := int(d / time.Minute)
	var parts []string
	for _, unit := range []struct {
		minutes int
		suffix  string
	}{{1440, "d"}, {60, "h"}, {1, "m"}} {
		if amount := minutes / unit.minutes; amount > 0 {
			parts = append(parts, fmt.Sprintf("%d%s", amount, unit.suffix))
			minutes %= unit.minutes
		}
	}
	if len(parts) == 0 {
		return "<1m"
	}
	return strings.Join(parts, " ")
}
