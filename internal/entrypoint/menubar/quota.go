package menubar

import (
	"cmp"
	"slices"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/quotaview"
)

type quotaWing struct {
	mark, period string
	remaining    float64
	stale        bool
	activityOnly bool
}

type quotaDetail struct {
	group, period, reset string
	remaining            *float64
}

type quotaSection struct {
	mark, resetCredits string
	rows               []quotaDetail
	stale              bool
}

func quotaWings(statuses []usecases.DaemonProviderReading, rates map[entity.SessionSource]float64,
	mark func(entity.SessionSource) string) (wings [2]quotaWing) {
	active := slices.ContainsFunc(statuses, func(status usecases.DaemonProviderReading) bool { return status.Active })
	ranked := slices.Clone(statuses)
	slices.SortStableFunc(ranked, func(a, b usecases.DaemonProviderReading) int {
		return cmp.Or(cmp.Compare(rates[b.Source], rates[a.Source]), b.LastPromptAt.Compare(a.LastPromptAt))
	})
	n := 0
	for _, status := range ranked {
		if active && !status.Active {
			continue
		}
		window, label := status.Quota.CompactWindow()
		if window == nil {
			if !active {
				continue
			}
			wings[n] = quotaWing{mark: mark(status.Source), period: "—", activityOnly: true}
		} else {
			wings[n] = quotaWing{mark: mark(status.Source), period: label,
				remaining: *window.RemainingPercent, stale: status.Stale || !status.Active}
		}
		n++
		if n == len(wings) {
			break
		}
	}
	if n == 0 {
		wings[0] = quotaWing{period: "Idle", activityOnly: true}
	}
	return wings
}

func quotaOverview(statuses []usecases.DaemonProviderReading, now time.Time, mark func(entity.SessionSource) string) []quotaSection {
	var sections []quotaSection
	for _, status := range statuses {
		if status.ActivityOnly {
			continue
		}
		section := quotaSection{mark: mark(status.Source), rows: detailRows(status.Quota), stale: status.Stale}
		if !status.Stale {
			section.resetCredits = quotaview.ResetCreditsLine(status.Quota.ResetCredits, now)
		}
		sections = append(sections, section)
	}
	return sections
}

func detailRows(snapshot entity.QuotaSnapshot) (rows []quotaDetail) {
	appendBuckets := func(group string, buckets []entity.QuotaBucket) {
		for _, bucket := range buckets {
			window := bucket.Window
			if window == nil {
				continue
			}
			reset := "reset unknown"
			if !window.ResetsAt.IsZero() {
				reset = "resets " + window.ResetsAt.Local().Format("Jan 02, 15:04")
			}
			rows = append(rows, quotaDetail{group: group, period: bucket.Label, reset: reset, remaining: window.RemainingPercent})
			group = ""
		}
	}
	windows := snapshot.Windows()
	appendBuckets("", windows[:])
	for _, group := range snapshot.Groups {
		appendBuckets(group.Name, group.Buckets)
	}
	return rows
}
