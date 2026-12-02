package menubar

import (
	"context"
	"fmt"
	"time"

	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
)

type Provider struct {
	Name   string
	Reader usecases.QuotaGetterUseCase
}

type providerStatus struct {
	name     string
	snapshot entity.QuotaSnapshot
	stale    bool
}

func tightestWindow(snapshot entity.QuotaSnapshot) (window *entity.QuotaWindow, label string) {
	if short := snapshot.FiveHour; short != nil && short.RemainingPercent != nil {
		window, label = short, "5h"
	}
	if week := snapshot.Weekly; week != nil && week.RemainingPercent != nil &&
		(window == nil || *week.RemainingPercent < *window.RemainingPercent) {
		window, label = week, "7d"
	}
	return
}

func quotaWings(statuses []providerStatus) [2]string {
	var wings [2]string
	n := 0
	for _, status := range statuses {
		window, label := tightestWindow(status.snapshot)
		if window == nil {
			continue
		}
		if status.stale {
			label += "*"
		}
		if n == 0 {
			wings[n] = fmt.Sprintf("[%s] %.0f%% %s", status.name, *window.RemainingPercent, label)
		} else {
			wings[n] = fmt.Sprintf("%s %.0f%% [%s]", label, *window.RemainingPercent, status.name)
		}
		n++
		if n == len(wings) {
			break
		}
	}
	return wings
}

func refreshQuotas(ctx context.Context, providers []Provider, statuses []providerStatus) {
	for i, provider := range providers {
		if ctx.Err() != nil {
			return
		}
		snapshot, err := provider.Reader.Execute(ctx)
		status := &statuses[i]
		window, _ := tightestWindow(snapshot)
		if err == nil || (window != nil && !snapshot.ObservedAt.Before(status.snapshot.ObservedAt)) {
			status.snapshot = snapshot
		}
		status.stale = err != nil || status.snapshot.Source == entity.QuotaSessionLog
	}
}

func pollQuotas(ctx context.Context, providers []Provider, update func([2]string)) {
	statuses := make([]providerStatus, len(providers))
	for i, provider := range providers {
		statuses[i].name = provider.Name
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		refreshQuotas(ctx, providers, statuses)
		if ctx.Err() != nil {
			return
		}
		update(quotaWings(statuses))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
