package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
	widgets "ass/pkg/tui"

	tea "charm.land/bubbletea/v2"
)

const quotaPollInterval = time.Minute

type quotaState struct {
	reader   usecases.QuotaGetterUseCase
	ctx      context.Context
	cancel   context.CancelFunc
	id       uint64
	loading  bool
	snapshot entity.QuotaSnapshot
	err      error
}

type quotaTick struct{ id uint64 }

type quotaLoaded struct {
	id       uint64
	snapshot entity.QuotaSnapshot
	err      error
}

func (m *model) openQuota() tea.Cmd {
	m.stopPreview()
	m.settings.mode = quotaMode
	q := &m.quota
	q.ctx, q.cancel = context.WithCancel(m.ctx)
	q.id++
	q.snapshot, q.err = entity.QuotaSnapshot{}, nil
	return m.loadQuota()
}

func (m *model) stopQuota() {
	q := &m.quota
	if q.cancel != nil {
		q.cancel()
		q.ctx, q.cancel, q.loading = nil, nil, false
	}
}

func (m *model) loadQuota() tea.Cmd {
	q := &m.quota
	if q.ctx == nil || q.loading {
		return nil
	}
	q.loading = true
	ctx, reader, id := q.ctx, q.reader, q.id
	return func() tea.Msg {
		if err := ctx.Err(); err != nil {
			return quotaLoaded{id: id, err: err}
		}
		if reader == nil {
			return quotaLoaded{id: id, err: errors.New("Codex quota reader unavailable")}
		}
		snapshot, err := reader.Execute(ctx)
		return quotaLoaded{id: id, snapshot: snapshot, err: err}
	}
}

func (m *model) acceptQuota(msg quotaLoaded) tea.Cmd {
	q := &m.quota
	if q.ctx == nil || q.id != msg.id {
		return nil
	}
	q.loading, q.err = false, msg.err
	if msg.snapshot.Available() && !msg.snapshot.ObservedAt.Before(q.snapshot.ObservedAt) {
		q.snapshot = msg.snapshot
	}
	return pollAfter(q.ctx, quotaPollInterval, quotaTick{id: q.id})
}

func (m *model) quotaView() string {
	q, now := m.quota, time.Now()
	lines := []string{"Codex quota",
		quotaWindowText("5h", q.snapshot.FiveHour, now),
		quotaWindowText("7d", q.snapshot.Weekly, now),
	}
	if q.snapshot.Available() {
		source := string(q.snapshot.Source)
		if q.snapshot.Source == entity.QuotaSessionLog {
			source += " (historical)"
		} else if q.err != nil {
			source += " (last reading)"
		}
		lines = append(lines, fmt.Sprintf("Source: %s · observed %s", source, q.snapshot.ObservedAt.Local().Format("Jan 02 15:04")))
	}
	if q.loading {
		lines = append(lines, "Checking Codex account…")
	} else if q.err != nil {
		lines = append(lines, "Live refresh unavailable: "+q.err.Error())
	}
	lines = append(lines, "Esc back")
	for i, line := range lines {
		lines[i] = widgets.RenderRow([]widgets.Cell{{Text: line}}, m.width)
	}
	return strings.Join(lines[:min(m.height, len(lines))], "\n")
}

func quotaWindowText(label string, window *entity.QuotaWindow, now time.Time) string {
	if window == nil {
		return label + ": no data"
	}
	if window.Duration > 0 {
		label = quotaDuration(window.Duration)
	}
	remaining := "remaining unknown"
	if window.RemainingPercent != nil {
		remaining = fmt.Sprintf("%.0f%% remaining", *window.RemainingPercent)
	}
	reset := "reset unknown"
	if !window.ResetsAt.IsZero() {
		reset = "reset time passed"
		if window.ResetsAt.After(now) {
			reset = "resets in " + quotaDuration(window.ResetsAt.Sub(now).Round(time.Minute))
		}
	}
	return label + ": " + remaining + " · " + reset
}

func quotaDuration(d time.Duration) string {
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
