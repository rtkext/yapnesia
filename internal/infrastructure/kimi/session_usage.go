package kimi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func (r *SessionRepository) RecentSessionUsage(ctx context.Context, since, now time.Time) ([]entity.SessionUsage, error) {
	root, err := os.OpenRoot(r.home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	index, err := r.index(ctx, root)
	if err != nil {
		return nil, err
	}
	var rows []entity.SessionUsage
	for _, row := range index {
		if err := ctx.Err(); err != nil {
			return rows, err
		}
		agents, _ := fs.ReadDir(root.FS(), row.Dir+"/agents")
		var state *sessionState
		var parentTitle string
		for _, agent := range agents {
			if !agent.IsDir() || !validAgent(agent.Name()) {
				continue
			}
			session := catalogSession{row, agent.Name()}
			info, err := root.Lstat(session.wire())
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.ModTime().Before(since) {
				continue
			}
			if state == nil {
				read := stateAt(ctx, root, row.Dir)
				state = &read
				parentTitle = stateTitle(read)
				if parentTitle == "" {
					parentTitle = firstPromptTitle(ctx, root, (catalogSession{row, "main"}).wire())
				}
			}
			metadata := session.metadata(*state, info)
			if metadata.Title == "" {
				metadata.Title = parentTitle
			}
			metadata.ModifiedAt = info.ModTime()
			rate := sessionUsageRate(ctx, root, session, since, now)
			usage := entity.SessionUsage{Session: metadata, TokensPerHour: rate}
			if metadata.ParentRef.ID != "" {
				usage.ParentTitle = parentTitle
			}
			rows = append(rows, usage)
		}
	}
	return rows, ctx.Err()
}

func sessionUsageRate(ctx context.Context, root *os.Root, session catalogSession, since, now time.Time) *float64 {
	var tokens float64
	var measured bool
	_, err := sessionfiles.ReadEdgeLines(ctx, root, session.wire(), 0, 512<<10, nil,
		func(line []byte, _ bool) (bool, error) {
			if !bytes.Contains(line, []byte("usage.record")) {
				return true, nil
			}
			var row struct {
				Type, AgentID, UsageScope string
				Time                      int64
				Usage                     *struct{ InputOther, InputCacheCreation, Output, InputCacheRead *int64 }
			}
			if json.Unmarshal(line, &row) != nil || row.Type != "usage.record" || row.UsageScope != "turn" ||
				row.AgentID != session.agent || row.Usage == nil {
				return true, nil
			}
			at, use := kimiTime(row.Time), row.Usage
			if at.Before(since) || at.After(now) {
				return true, nil
			}
			count := 0.0
			var valid bool
			// Cache reads contribute evidence, but not fresh token throughput.
			for i, value := range []*int64{use.InputOther, use.InputCacheCreation, use.Output, use.InputCacheRead} {
				if value == nil {
					continue
				}
				if *value < 0 {
					return true, nil
				}
				valid = true
				if i < 3 {
					count += float64(*value)
				}
			}
			tokens += count
			measured = measured || valid
			return true, nil
		})
	if err != nil || !measured {
		return nil
	}
	rate := tokens * (float64(time.Hour) / float64(now.Sub(since)))
	return &rate
}
