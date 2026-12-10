package codex

import (
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
)

type quotaWindowInput struct {
	usedPercent *float64
	minutes     *int
	reset       int64
}

// OAuth and rollout records use different snake_case names for the same fields.
type quotaSnakeWindow struct {
	UsedPercent        *float64 `json:"used_percent"`
	RemainingPercent   *float64 `json:"remaining_percent"`
	WindowMinutes      *int     `json:"window_minutes"`
	LimitWindowSeconds *int     `json:"limit_window_seconds"`
	ResetAt            int64    `json:"reset_at"`
	ResetsAt           int64    `json:"resets_at"`
	ResetsIn           *int64   `json:"resets_in_seconds"`
}

func (w *quotaSnakeWindow) window(observedAt time.Time) *quotaWindowInput {
	if w == nil {
		return nil
	}
	minutes := w.WindowMinutes
	if minutes == nil && w.LimitWindowSeconds != nil {
		value := *w.LimitWindowSeconds / 60
		minutes = &value
	}
	used := w.UsedPercent
	if w.RemainingPercent != nil {
		value := 100 - *w.RemainingPercent
		used = &value
	}
	reset := max(w.ResetAt, w.ResetsAt)
	if w.ResetsIn != nil && *w.ResetsIn >= 0 && *w.ResetsIn <= 62*24*60*60 {
		reset = observedAt.Add(time.Duration(*w.ResetsIn) * time.Second).Unix()
	}
	return &quotaWindowInput{used, minutes, reset}
}

func normalizeQuota(source entity.QuotaSource, observedAt time.Time, plan string, primary, secondary *quotaWindowInput) entity.QuotaSnapshot {
	snapshot := entity.QuotaSnapshot{Source: source, ObservedAt: observedAt}
	free := strings.EqualFold(plan, "free")
	hasLength := (primary != nil && primary.minutes != nil) || (secondary != nil && secondary.minutes != nil)
	if !hasLength {
		if free {
			first, second := quotaWindow(primary, 0), quotaWindow(secondary, 0)
			if (first == nil) != (second == nil) {
				snapshot.Monthly = first
				if first == nil {
					snapshot.Monthly = second
				}
			}
			return snapshot
		}
		// In legacy replies a lone primary slot is ambiguous, not necessarily 5h.
		if secondary != nil {
			snapshot.FiveHour = quotaWindow(primary, 300)
			snapshot.Weekly = quotaWindow(secondary, 10080)
		}
		return snapshot
	}
	for _, w := range [2]*quotaWindowInput{primary, secondary} {
		if w == nil || w.minutes == nil {
			continue
		}
		minutes := *w.minutes
		switch {
		case minutes >= 28*24*60 && minutes <= 31*24*60 && snapshot.Monthly == nil:
			snapshot.Monthly = quotaWindow(w, minutes)
		case minutes > 0 && minutes < 24*60 && snapshot.FiveHour == nil:
			snapshot.FiveHour = quotaWindow(w, minutes)
		case minutes == 7*24*60 && snapshot.Weekly == nil:
			snapshot.Weekly = quotaWindow(w, minutes)
		}
	}
	if free && snapshot.Monthly != nil {
		snapshot.FiveHour, snapshot.Weekly = nil, nil
	}
	return snapshot
}

func quotaWindow(w *quotaWindowInput, minutes int) *entity.QuotaWindow {
	if w == nil || (w.usedPercent == nil && w.reset <= 0) {
		return nil
	}
	window := entity.QuotaWindow{Duration: time.Duration(minutes) * time.Minute}
	if w.usedPercent != nil {
		if *w.usedPercent < -0.5 || *w.usedPercent > 100.5 {
			return nil
		}
		remaining := max(0, min(100, 100-*w.usedPercent))
		window.RemainingPercent = &remaining
	}
	if w.reset > 0 {
		window.ResetsAt = time.Unix(w.reset, 0)
	}
	return &window
}
