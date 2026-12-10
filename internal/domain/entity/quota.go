package entity

import "time"

type QuotaSource string

const (
	QuotaOAuth      QuotaSource = "OAuth"
	QuotaAPIKey     QuotaSource = "API key"
	QuotaAppServer  QuotaSource = "App Server"
	QuotaSessionLog QuotaSource = "JSONL"
	QuotaCLI        QuotaSource = "CLI"
)

type QuotaWindow struct {
	Duration         time.Duration
	RemainingPercent *float64
	ResetsAt         time.Time
}

type QuotaResetCredits struct {
	Available     int
	NextExpiresAt time.Time
}

type QuotaSnapshot struct {
	FiveHour, Weekly, Monthly *QuotaWindow
	ResetCredits              *QuotaResetCredits // Nil when the provider did not report this.
	Groups                    []QuotaGroup
	ObservedAt                time.Time
	Source                    QuotaSource
}

func (s QuotaSnapshot) Available() bool {
	if s.FiveHour != nil || s.Weekly != nil || s.Monthly != nil {
		return true
	}
	for _, group := range s.Groups {
		for _, bucket := range group.Buckets {
			if bucket.Window != nil {
				return true
			}
		}
	}
	return false
}

type QuotaGroup struct {
	Name    string
	Buckets []QuotaBucket
}

type QuotaBucket struct {
	Label  string
	Window *QuotaWindow
}

func (s QuotaSnapshot) Windows() [3]QuotaBucket {
	return [3]QuotaBucket{{"5h", s.FiveHour}, {"7d", s.Weekly}, {"mo", s.Monthly}}
}

// CompactWindow selects the known limit displayed in a compact quota widget.
func (s QuotaSnapshot) CompactWindow() (window *QuotaWindow, label string) {
	for _, bucket := range s.Windows() {
		candidate := bucket.Window
		if candidate == nil || candidate.RemainingPercent == nil {
			continue
		}
		if bucket.Label == "mo" {
			// A monthly cap takes priority if it blocks usage beyond the next short reset.
			if window == nil || *candidate.RemainingPercent <= 0 {
				window, label = candidate, bucket.Label
			}
			continue
		}
		if window == nil || *candidate.RemainingPercent < *window.RemainingPercent {
			window, label = candidate, bucket.Label
		}
	}
	for _, group := range s.Groups {
		for _, bucket := range group.Buckets {
			candidate := bucket.Window
			if candidate == nil || candidate.RemainingPercent == nil {
				continue
			}
			if window == nil || *candidate.RemainingPercent < *window.RemainingPercent ||
				(*candidate.RemainingPercent == *window.RemainingPercent && candidate.Duration > 0 && candidate.Duration < window.Duration) {
				window, label = candidate, bucket.Label
			}
		}
	}
	return
}
