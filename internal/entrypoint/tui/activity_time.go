package tui

import (
	"fmt"
	"slices"
	"time"

	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type activityTick time.Time

func sessionActivity(session entity.SessionMetadata) time.Time {
	if session.ModifiedAt.IsZero() {
		return session.StartedAt
	}
	return session.ModifiedAt
}

func formatActivityTime(activity, now time.Time, table entity.TableSettings) string {
	if activity.IsZero() {
		return "—"
	}
	if table.DateMode != entity.DateRelative {
		return activity.Local().Format(table.DateFormat)
	}
	const day = 24 * time.Hour
	elapsed := now.Sub(activity)
	switch {
	case elapsed < time.Minute:
		return "now"
	case elapsed < time.Hour:
		return fmt.Sprintf("%dm ago", elapsed/time.Minute)
	case elapsed < day:
		return fmt.Sprintf("%dh ago", elapsed/time.Hour)
	default:
		return fmt.Sprintf("%dd ago", elapsed/day)
	}
}

func (m *model) activityCells(columns []string, start, end int) ([]string, int) {
	if !slices.Contains(columns, "date") {
		return nil, 0
	}
	labels := make([]string, end-start)
	width := len("DATE")
	for i := start; i < end; i++ {
		item := m.items[m.rows[i].index]
		activity := item.modifiedAt
		if item.inspectedActivity.After(activity) {
			activity = item.inspectedActivity
		}
		label := formatActivityTime(activity, m.activityNow, m.settings.table)
		labels[i-start] = label
		width = max(width, ansi.StringWidth(label))
	}
	return labels, width
}

func (m *model) nextActivityTick() tea.Cmd {
	if m.activityTickPending || m.settings.table.DateMode != entity.DateRelative ||
		(m.settings.mode != episodeMode && !slices.Contains(m.settings.table.Columns, "date")) {
		return nil
	}
	m.activityTickPending = true
	ctx := m.ctx
	return func() tea.Msg {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil
		case now := <-timer.C:
			return activityTick(now)
		}
	}
}
