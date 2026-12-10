package usecases

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type daemonQuotaReader func(context.Context) (entity.QuotaSnapshot, error)

func (f daemonQuotaReader) Read(ctx context.Context) (entity.QuotaSnapshot, error) { return f(ctx) }

type daemonFundsReader struct {
	reads atomic.Int32
}

func (*daemonFundsReader) Kind() entity.OpenRouterKeyKind { return entity.OpenRouterManagementKey }
func (r *daemonFundsReader) Read(context.Context) (entity.OpenRouterFunds, error) {
	if r.reads.Add(1) > 1 {
		return entity.OpenRouterFunds{}, errors.New("offline")
	}
	balance := 42.25
	return entity.OpenRouterFunds{RemainingUSD: &balance}, nil
}

func waitDaemonFrame(t *testing.T, frames <-chan DaemonUsageSnapshot, match func(DaemonUsageSnapshot) bool) DaemonUsageSnapshot {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case frame, open := <-frames:
			if !open {
				t.Fatal("collector closed without the expected snapshot")
			}
			if match(frame) {
				return frame
			}
		case <-timeout:
			t.Fatal("timed out waiting for collector snapshot")
		}
	}
}

func TestDaemonUsageRefreshesOnlyActiveAccountsUnlessRequested(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	source := entity.SessionSourceCodex
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	clock := func() time.Time { return now.Add(time.Duration(elapsed.Load())) }
	ticks, overview := make(chan time.Time), make(chan struct{})
	local := make(chan struct{}, 1)
	usage := make(chan []entity.SessionUsage)
	var reads atomic.Int32
	funds := new(daemonFundsReader)
	frames := make(chan DaemonUsageSnapshot, 1)
	zero := 0.0
	go collectDaemonUsage(ctx, DaemonUsageOptions{
		Providers: []ports.QuotaProvider{{Source: source, Reader: daemonQuotaReader(func(context.Context) (entity.QuotaSnapshot, error) {
			switch reads.Add(1) {
			case 1:
				return entity.QuotaSnapshot{Groups: []entity.QuotaGroup{{Name: "Models",
					Buckets: []entity.QuotaBucket{{Label: "7d", Window: &entity.QuotaWindow{RemainingPercent: &zero}}}}}, ObservedAt: now}, nil
			case 2:
				return entity.QuotaSnapshot{Weekly: &entity.QuotaWindow{RemainingPercent: &zero},
					ObservedAt: now.Add(-time.Hour), Source: entity.QuotaSessionLog}, errors.New("offline")
			default:
				return entity.QuotaSnapshot{Monthly: &entity.QuotaWindow{RemainingPercent: &zero}, ObservedAt: clock()}, nil
			}
		})}},
		Sessions: func(ctx context.Context) ([]entity.SessionUsage, error) {
			select {
			case rows := <-usage:
				return rows, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Funds: funds, RefreshOverview: overview, RefreshSessions: local,
	}, ticks, clock, frames)
	sendUsage := func(rows []entity.SessionUsage) {
		t.Helper()
		select {
		case usage <- rows:
		case <-time.After(3 * time.Second):
			t.Fatal("collector did not start a local sample")
		}
	}
	sendUsage(nil)
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Idle && f.Rates != nil })
	if reads.Load() != 0 || funds.reads.Load() != 0 {
		t.Fatal("idle startup made an automatic network request")
	}
	overview <- struct{}{}
	first := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool {
		return len(f.Providers[0].Quota.Groups) == 1 && f.Funds.Value != nil
	})
	if !first.Idle || *first.Funds.Value.RemainingUSD != 42.25 || first.Funds.Kind != entity.OpenRouterManagementKey {
		t.Fatalf("explicit overview changed idle or lost typed balance: %+v", first)
	}

	rate := 2400.0
	rows := []entity.SessionUsage{{Session: entity.SessionMetadata{Ref: entity.SessionRef{ID: "child", Source: source}}, TokensPerHour: &rate}}
	overview <- struct{}{}
	local <- struct{}{}
	sendUsage(rows)
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return !f.Idle && f.Rates[source] == rate })
	if reads.Load() != 1 || funds.reads.Load() != 1 {
		t.Fatal("refresh within the cooldown made another network request")
	}

	elapsed.Store(int64(time.Minute))
	newRate := 3600.0
	rows = []entity.SessionUsage{{Session: rows[0].Session, TokensPerHour: &newRate}}
	local <- struct{}{}
	sendUsage(rows)
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return !f.Idle && f.Rates[source] == newRate })
	if reads.Load() != 1 || funds.reads.Load() != 1 {
		t.Fatal("manual session-usage refresh made a network request")
	}
	ticks <- clock()
	sendUsage(rows)
	failed := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Providers[0].Stale && f.Funds.Stale })
	if len(failed.Providers[0].Quota.Groups) != 1 || *failed.Funds.Value.RemainingUSD != 42.25 {
		t.Fatal("quota or balance failure replaced the last usable reading")
	}
	if first.Providers[0].Active || first.Providers[0].Stale || first.Funds.Stale {
		t.Fatal("a later refresh mutated an already published snapshot")
	}

	elapsed.Store(int64(2 * time.Minute))
	ticks <- clock()
	sendUsage(nil)
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Idle && len(f.Sessions) == 0 })
	if reads.Load() != 2 || funds.reads.Load() != 2 {
		t.Fatal("cached quotas or balance caused background reads while idle")
	}
	overview <- struct{}{}
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool {
		q := f.Providers[0].Quota
		return f.Idle && q.Monthly != nil && len(q.Groups) == 0
	})
}

func TestDaemonUsagePublishesWhileQuotaReadIsBlockedAndStopsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	local := make(chan struct{}, 1)
	woke, stopped := make(chan struct{}), make(chan struct{})
	source := entity.SessionSourceCodex
	var scans, fastReads atomic.Int32
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	clock := func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	ticks, frames := make(chan time.Time), make(chan DaemonUsageSnapshot, 1)
	go collectDaemonUsage(ctx, DaemonUsageOptions{
		Providers: []ports.QuotaProvider{
			{Source: source, Reader: daemonQuotaReader(func(ctx context.Context) (entity.QuotaSnapshot, error) {
				close(woke)
				<-ctx.Done()
				close(stopped)
				return entity.QuotaSnapshot{}, ctx.Err()
			})},
			{Source: entity.SessionSourceKimi, Reader: daemonQuotaReader(func(context.Context) (entity.QuotaSnapshot, error) {
				n := 70 + float64(fastReads.Add(1))
				return entity.QuotaSnapshot{Monthly: &entity.QuotaWindow{RemainingPercent: &n}}, nil
			})},
		},
		LastPromptAt: func(context.Context, entity.SessionSource) time.Time { return clock() },
		Sessions: func(context.Context) ([]entity.SessionUsage, error) {
			if scans.Add(1) == 1 {
				return nil, nil
			}
			n := 200.0
			return []entity.SessionUsage{{Session: entity.SessionMetadata{Ref: entity.SessionRef{Source: source}}, TokensPerHour: &n}}, nil
		},
		RefreshSessions: local,
	}, ticks, clock, frames)
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Providers[1].Quota.Monthly != nil })
	select {
	case <-woke:
	case <-time.After(3 * time.Second):
		t.Fatal("expected blocked quota request")
	}
	local <- struct{}{}
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Rates[source] == 200 })
	elapsed.Store(int64(time.Minute))
	ticks <- clock()
	waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool {
		window := f.Providers[1].Quota.Monthly
		return window != nil && *window.RemainingPercent == 72
	})
	cancel()
	for range frames {
	}
	select {
	case <-stopped:
	default:
		t.Fatal("collector closed before the quota worker stopped")
	}
}

func TestDaemonUsageDoesNotUseCachedRatesAsCurrentActivity(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	source := entity.SessionSourceKimi
	ticks := make(chan time.Time)
	frames := make(chan DaemonUsageSnapshot, 1)
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	var scans atomic.Int32
	clock := func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	go collectDaemonUsage(ctx, DaemonUsageOptions{
		Providers: []ports.QuotaProvider{{Source: source}},
		Sessions: func(context.Context) ([]entity.SessionUsage, error) {
			if scans.Add(1) > 1 {
				return nil, errors.New("offline")
			}
			zero, parent, child := 0.0, 1000.0, 1400.0
			return []entity.SessionUsage{
				{Session: entity.SessionMetadata{Ref: entity.SessionRef{ID: "parent", Source: source}}, TokensPerHour: &parent},
				{Session: entity.SessionMetadata{Ref: entity.SessionRef{ID: "child", Source: source}}, TokensPerHour: &child},
				{Session: entity.SessionMetadata{Ref: entity.SessionRef{ID: "empty", Source: source}}, TokensPerHour: &zero},
				{Session: entity.SessionMetadata{Ref: entity.SessionRef{ID: "unknown", Source: entity.SessionSourceOpenCode}}},
			}, nil
		},
	}, ticks, clock, frames)
	measured := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return !f.Idle })
	if measured.Rates[source] != 2400 || len(measured.Rates) != 1 {
		t.Fatalf("unexpected totals for measured sessions: %v", measured.Rates)
	}
	for i, age := range []time.Duration{30 * time.Second, 5 * time.Minute} {
		elapsed.Store(int64(age))
		ticks <- clock()
		f := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.UsageFailed })
		if !f.Idle || len(f.Rates) != 0 || (len(f.Sessions) > 0) != (i == 0) {
			t.Fatalf("cached observations at age %s: %+v", age, f)
		}
	}
}

func TestWatchDaemonUsageStartsIdleWithoutProviders(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	frames := WatchDaemonUsage(ctx, DaemonUsageOptions{})
	f := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Idle && f.Rates != nil })
	if len(f.Providers) != 0 || f.Funds.Value != nil {
		t.Fatalf("unconfigured sources must not produce synthetic readings: %+v", f)
	}
}

func TestDaemonSnapshotIncludesPromptOrderWithoutTreatingOldOrFuturePromptsAsActive(t *testing.T) {
	now := time.Now()
	recent, old := now.Add(-time.Minute), now.Add(-20*time.Minute)
	prompts := map[entity.SessionSource]time.Time{
		entity.SessionSourceCodex:    recent,
		entity.SessionSourceKimi:     old,
		entity.SessionSourceOpenCode: now.Add(time.Hour),
	}
	frames := WatchDaemonUsage(t.Context(), DaemonUsageOptions{
		Providers: []ports.QuotaProvider{
			{Source: entity.SessionSourceCodex}, {Source: entity.SessionSourceKimi}, {Source: entity.SessionSourceOpenCode},
		},
		LastPromptAt: func(_ context.Context, source entity.SessionSource) time.Time { return prompts[source] },
	})
	frame := waitDaemonFrame(t, frames, func(f DaemonUsageSnapshot) bool { return f.Rates != nil })
	codex, kimi, opencode := frame.Providers[0], frame.Providers[1], frame.Providers[2]
	if frame.Idle || !codex.Active || !codex.LastPromptAt.Equal(recent) || kimi.Active || !kimi.LastPromptAt.Equal(old) ||
		opencode.Active || !opencode.LastPromptAt.IsZero() {
		t.Fatalf("unexpected prompt activity: %+v", frame.Providers)
	}
}
