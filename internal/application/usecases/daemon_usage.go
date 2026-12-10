package usecases

import (
	"context"
	"slices"
	"sync"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

const daemonSampleInterval = 30 * time.Second
const daemonQuotaInterval = time.Minute

type DaemonUsageOptions struct {
	Providers       []ports.QuotaProvider // A nil reader represents an activity-only provider.
	LastPromptAt    func(context.Context, entity.SessionSource) time.Time
	Sessions        func(context.Context) ([]entity.SessionUsage, error)
	Funds           ports.OpenRouterFundsRepository
	RefreshOverview <-chan struct{}
	RefreshSessions <-chan struct{}
}

type DaemonProviderReading struct {
	Source       entity.SessionSource
	LastPromptAt time.Time
	Active       bool
	ActivityOnly bool
	Quota        entity.QuotaSnapshot
	Stale        bool
}

type DaemonFundsReading struct {
	Kind  entity.OpenRouterKeyKind
	Value *entity.OpenRouterFunds
	Stale bool
}

// DaemonUsageSnapshot is read-only. Receivers may skip intermediate revisions.
type DaemonUsageSnapshot struct {
	Providers   []DaemonProviderReading
	Rates       map[entity.SessionSource]float64
	Sessions    []entity.SessionUsage
	UsageFailed bool
	Idle        bool
	Funds       DaemonFundsReading
}

func WatchDaemonUsage(ctx context.Context, options DaemonUsageOptions) <-chan DaemonUsageSnapshot {
	frames := make(chan DaemonUsageSnapshot, 1)
	options.Providers = slices.Clone(options.Providers)
	go func() {
		ticker := time.NewTicker(daemonSampleInterval)
		defer ticker.Stop()
		collectDaemonUsage(ctx, options, ticker.C, time.Now, frames)
	}()
	return frames
}

type daemonPromptActivity struct {
	lastPrompt time.Time
	active     bool
}

type daemonLocalSample struct {
	rows     []entity.SessionUsage
	rates    map[entity.SessionSource]float64
	activity []daemonPromptActivity
	failed   bool
}

func sampleDaemonUsage(ctx context.Context, options DaemonUsageOptions, now func() time.Time) daemonLocalSample {
	sample := daemonLocalSample{activity: make([]daemonPromptActivity, len(options.Providers)), rates: make(map[entity.SessionSource]float64)}
	if options.Sessions != nil {
		rows, err := options.Sessions(ctx)
		sample.rows, sample.failed = rows, err != nil
		for _, row := range rows {
			if row.TokensPerHour != nil {
				sample.rates[row.Session.Ref.Source] += *row.TokensPerHour
			}
		}
	}
	for i, provider := range options.Providers {
		var lastPrompt time.Time
		if options.LastPromptAt != nil && ctx.Err() == nil {
			lastPrompt = options.LastPromptAt(ctx, provider.Source)
		}
		at := now()
		if lastPrompt.After(at) {
			lastPrompt = time.Time{}
		}
		sample.activity[i] = daemonPromptActivity{
			lastPrompt: lastPrompt,
			active:     sample.rates[provider.Source] > 0 || recentPrompt(lastPrompt, at),
		}
	}
	return sample
}

type daemonQuotaResult struct {
	i     int
	quota entity.QuotaSnapshot
	err   error
}

func collectDaemonUsage(ctx context.Context, options DaemonUsageOptions, ticks <-chan time.Time, now func() time.Time, frames chan DaemonUsageSnapshot) {
	var workers sync.WaitGroup
	defer close(frames)
	defer workers.Wait()
	current := DaemonUsageSnapshot{Idle: true, Providers: make([]DaemonProviderReading, len(options.Providers))}
	for i, provider := range options.Providers {
		current.Providers[i] = DaemonProviderReading{Source: provider.Source, ActivityOnly: provider.Reader == nil}
	}
	if options.Funds != nil {
		current.Funds.Kind = options.Funds.Kind()
	}
	type attempt struct {
		at   time.Time
		busy bool
	}
	attempts := make([]attempt, len(options.Providers))
	var fundsAttempt attempt
	type fundsResult struct {
		value entity.OpenRouterFunds
		err   error
	}
	publish := func() {
		frame := current
		frame.Providers = slices.Clone(current.Providers)
		at := now()
		for i, provider := range frame.Providers {
			if !provider.Active && at.Sub(attempts[i].at) >= daemonQuotaInterval {
				frame.Providers[i].Stale = true
			}
		}
		select {
		case <-frames:
		default:
		}
		frames <- frame
	}
	quotas, funds := make(chan daemonQuotaResult), make(chan fundsResult)
	refresh := func(overview bool) {
		at := now()
		for i, provider := range options.Providers {
			last := &attempts[i]
			if provider.Reader == nil || (!overview && !current.Providers[i].Active) ||
				last.busy || at.Sub(last.at) < daemonQuotaInterval {
				continue
			}
			*last = attempt{at: at, busy: true}
			workers.Go(func() {
				quota, err := provider.Reader.Read(ctx)
				select {
				case quotas <- daemonQuotaResult{i, quota, err}:
				case <-ctx.Done():
				}
			})
		}
		if current.Funds.Kind != entity.OpenRouterKeyNone && (overview || !current.Idle) &&
			!fundsAttempt.busy && at.Sub(fundsAttempt.at) >= daemonQuotaInterval {
			fundsAttempt = attempt{at: at, busy: true}
			workers.Go(func() {
				value, err := options.Funds.Read(ctx)
				select {
				case funds <- fundsResult{value, err}:
				case <-ctx.Done():
				}
			})
		}
	}
	samples := make(chan daemonLocalSample)
	var sampling, backgroundSample, pendingSample, pendingBackground bool
	var lastSessionSample time.Time
	sample := func(background bool) {
		if sampling {
			pendingSample = true
			pendingBackground = pendingBackground || background
			return
		}
		sampling, backgroundSample = true, background
		workers.Go(func() {
			result := sampleDaemonUsage(ctx, options, now)
			select {
			case samples <- result:
			case <-ctx.Done():
			}
		})
	}
	overviewIntents, sessionIntents := options.RefreshOverview, options.RefreshSessions
	publish()
	sample(true)
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				ticks = nil
				continue
			}
			sample(true)
		case _, ok := <-sessionIntents:
			if !ok {
				sessionIntents = nil
				continue
			}
			sample(false)
		case _, ok := <-overviewIntents:
			if !ok {
				overviewIntents = nil
				continue
			}
			refresh(true)
		case local := <-samples:
			sampling = false
			current.Rates, current.UsageFailed = local.rates, local.failed
			at := now()
			if !local.failed || len(local.rows) != 0 {
				current.Sessions = local.rows
				lastSessionSample = at
			} else if at.Sub(lastSessionSample) >= sessionUsageWindow {
				current.Sessions = nil
			}
			current.Idle = true
			for i, activity := range local.activity {
				current.Providers[i].Active = activity.active
				current.Providers[i].LastPromptAt = activity.lastPrompt
				current.Idle = current.Idle && !activity.active
			}
			if backgroundSample {
				refresh(false)
			}
			publish()
			if pendingSample {
				sample(pendingBackground)
				pendingSample, pendingBackground = false, false
			}
		case result := <-quotas:
			attempts[result.i].busy = false
			reading := &current.Providers[result.i]
			window, _ := result.quota.CompactWindow()
			if result.err == nil || (window != nil && !result.quota.ObservedAt.Before(reading.Quota.ObservedAt)) {
				reading.Quota = result.quota
			}
			reading.Stale = result.err != nil || reading.Quota.Source == entity.QuotaSessionLog
			publish()
		case result := <-funds:
			fundsAttempt.busy = false
			if result.err == nil {
				current.Funds.Value = &result.value
			}
			current.Funds.Stale = result.err != nil
			publish()
		}
	}
}
