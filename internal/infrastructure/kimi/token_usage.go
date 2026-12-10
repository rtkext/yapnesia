package kimi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func (r *SessionRepository) ReadTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	root, err := os.OpenRoot(r.home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()

	index, issues := r.index(ctx, root)
	totals := make(entity.TokenUsageTotals)
	for _, row := range index {
		if err := ctx.Err(); err != nil {
			return totals, err
		}
		agents, err := fs.ReadDir(root.FS(), row.Dir+"/agents")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			issues = errors.Join(issues, err)
		}
		for _, agent := range agents {
			if !agent.IsDir() || !validAgent(agent.Name()) {
				continue
			}
			session := catalogSession{row, agent.Name()}
			err := readWireTokenUsage(ctx, root, session, since, until, totals)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				issues = errors.Join(issues, err)
			}
		}
	}
	return totals, issues
}

func readWireTokenUsage(ctx context.Context, root *os.Root, session catalogSession, since, until time.Time, totals entity.TokenUsageTotals) error {
	_, err := readWireTokenEvents(ctx, root, session, func(event entity.TokenUsageEvent) {
		if !event.At.Before(since) && !event.At.After(until) {
			totals.Add(entity.TokenUsageKey{Agent: entity.SessionSourceKimi, Model: event.Model, Project: event.Project}, event.Usage)
		}
	})
	return err
}

func readWireTokenEvents(ctx context.Context, root *os.Root, session catalogSession, visit func(entity.TokenUsageEvent)) (fs.FileInfo, error) {
	return sessionfiles.ReadAvailableLines(ctx, root, session.wire(), func(line []byte, terminated bool) (bool, error) {
		if !bytes.Contains(line, []byte(`"usage.record"`)) {
			return true, nil
		}
		var row struct {
			Type, AgentID, UsageScope, Model string
			Time                             int64
			Usage                            *struct {
				InputOther, InputCacheCreation, Output int64
				InputCacheRead                         *int64
			}
		}
		if err := json.Unmarshal(line, &row); err != nil {
			if !terminated && !json.Valid(line) {
				return false, nil
			}
			return false, err
		}
		if row.Type != "usage.record" || row.AgentID != session.agent || row.UsageScope != "turn" || row.Usage == nil {
			return true, nil
		}
		at := kimiTime(row.Time)
		if at.IsZero() {
			return true, nil
		}
		u := row.Usage
		var cached int64
		if u.InputCacheRead != nil {
			cached = *u.InputCacheRead
		}
		var count entity.TokenUsage
		for _, n := range []int64{u.InputOther, u.InputCacheCreation, cached, u.Output} {
			if n < 0 || math.MaxInt64-count.Total < n {
				return true, nil
			}
			count.Total += n
		}
		if u.InputCacheRead != nil {
			count.CacheableInput, count.CachedInput = count.Total-u.Output, cached
		}
		if count.Total > 0 {
			visit(entity.TokenUsageEvent{At: at, Model: row.Model, Project: session.row.WorkDir, Usage: count})
		}
		return true, nil
	})
}
