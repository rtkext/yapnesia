package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ass/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type readQuotaFunc func(context.Context) (entity.QuotaSnapshot, error)

func (f readQuotaFunc) Execute(ctx context.Context) (entity.QuotaSnapshot, error) { return f(ctx) }

func TestQuotaCommandRefreshesOnlyWhileOpenAndKeepsLastReading(t *testing.T) {
	first := row("first")
	m := testModel(t, transcript(first, "assistant", "Selected transcript"))
	loadInitialSession(t, m)
	calls := 0
	m.quota.reader = readQuotaFunc(func(context.Context) (entity.QuotaSnapshot, error) {
		calls++
		if calls > 1 {
			return entity.QuotaSnapshot{}, errors.New("offline")
		}
		percent := 0.0
		return entity.QuotaSnapshot{
			ObservedAt: time.Now(), Source: entity.QuotaAppServer,
			Weekly: &entity.QuotaWindow{Duration: 7 * 24 * time.Hour, RemainingPercent: &percent},
		}, nil
	})
	view := func() string { return ansi.Strip(m.View().Content) }
	firstRead := enterCommand(m, "quota")
	if got := view(); !strings.Contains(got, "Codex quota") || strings.Contains(got, "Selected transcript") {
		t.Fatalf("quota should replace the session browser: %q", got)
	}
	timer := deliver(t, m, firstRead)
	if got := view(); calls != 1 || timer == nil || !strings.Contains(got, "5h: no data") ||
		!strings.Contains(got, "7d: 0% remaining") || !strings.Contains(got, "App Server") {
		t.Fatalf("wrong first quota reading: calls=%d view=%q", calls, got)
	}

	tick := quotaTick{id: m.quota.id}
	_, refresh := m.Update(tick)
	timer = deliver(t, m, refresh)
	if got := view(); calls != 2 || timer == nil || !strings.Contains(got, "7d: 0% remaining") || !strings.Contains(got, "offline") {
		t.Fatalf("refresh failure should keep the prior reading and rearm polling: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if timer() != nil {
		t.Fatal("Esc did not cancel the pending timer")
	}
	_, cmd := m.Update(tick)
	if got := view(); cmd != nil || calls != 2 || !strings.Contains(got, "Selected transcript") || strings.Contains(got, "Codex quota") {
		t.Fatalf("closed quota should not keep polling or replace the selection: %q", got)
	}
}
