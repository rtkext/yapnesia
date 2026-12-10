package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func (r *SessionRepository) RecentSessionUsage(ctx context.Context, since, now time.Time) ([]entity.SessionUsage, error) {
	root, err := r.openHome(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	names := threadNames(ctx, root)
	files, err := sessionfiles.ScanAvailable(ctx, root, []string{"sessions"}, isRollout, func(ctx context.Context, path string) (*entity.SessionUsage, error) {
		info, err := root.Lstat(path)
		if err != nil || info.ModTime().Before(since) {
			return nil, nil
		}
		entry, err := readCatalogEntry(ctx, root, path, names)
		if err != nil || entry.metadata.Ref.ID == "" {
			return nil, err
		}
		entry.metadata.ModifiedAt = info.ModTime()
		rate, err := readUsageRate(ctx, root, path, since, now)
		return &entity.SessionUsage{
			Session: entry.metadata, ParentTitle: names[entry.metadata.ParentRef.ID], TokensPerHour: rate,
		}, err
	})
	latest := make(map[string]*entity.SessionUsage)
	for _, row := range files {
		if row == nil {
			continue
		}
		id := row.Session.Ref.ID
		if old := latest[id]; old == nil || row.Session.ModifiedAt.After(old.Session.ModifiedAt) {
			latest[id] = row
		}
	}
	rows := make([]entity.SessionUsage, 0, len(latest))
	for _, row := range latest {
		rows = append(rows, *row)
	}
	return rows, err
}

func readUsageRate(ctx context.Context, root *os.Root, path string, since, now time.Time) (*float64, error) {
	var previousAt time.Time
	var previous int64
	var tokens float64
	var measured bool
	_, err := sessionfiles.ReadEdgeLines(ctx, root, path, 0, 512<<10, nil,
		func(line []byte, _ bool) (bool, error) {
			if !bytes.Contains(line, []byte("token_count")) {
				return true, nil
			}
			var row struct {
				Type, Timestamp string
				Payload         struct {
					Type string
					Info struct {
						Total struct {
							Tokens *int64 `json:"total_tokens"`
							Cached int64  `json:"cached_input_tokens"`
						} `json:"total_token_usage"`
					}
				}
			}
			if json.Unmarshal(line, &row) != nil || row.Type != "event_msg" || row.Payload.Type != "token_count" {
				return true, nil
			}
			at, usage := timestamp(row.Timestamp), row.Payload.Info.Total
			if at.IsZero() || at.After(now) || at.Before(previousAt) || usage.Tokens == nil ||
				*usage.Tokens < 0 || usage.Cached < 0 || usage.Cached > *usage.Tokens {
				return true, nil
			}
			value := *usage.Tokens - usage.Cached
			if !previousAt.IsZero() && !at.Before(since) && value >= previous {
				tokens += float64(value - previous)
				measured = true
			}
			previousAt, previous = at, value
			return true, nil
		})
	if err != nil || !measured {
		return nil, err
	}
	rate := tokens * (float64(time.Hour) / float64(now.Sub(since)))
	return &rate, nil
}
