package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func readLogQuota(ctx context.Context, home string, now time.Time) entity.QuotaSnapshot {
	root, err := os.OpenRoot(home)
	if err != nil {
		return entity.QuotaSnapshot{}
	}
	defer root.Close()
	dirs := []string{"sessions"}
	for days := 0; days <= 10; days++ {
		dirs = append(dirs, path.Join("sessions", now.AddDate(0, 0, -days).Format("2006/01/02")))
	}
	type rollout struct {
		path string
		time time.Time
	}
	var files []rollout
	for _, directory := range dirs {
		if ctx.Err() != nil {
			return entity.QuotaSnapshot{}
		}
		entries, err := fs.ReadDir(root.FS(), directory)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && isRollout(entry.Name()) {
				if info, err := entry.Info(); err == nil {
					files = append(files, rollout{path.Join(directory, entry.Name()), info.ModTime()})
				}
			}
		}
	}
	slices.SortFunc(files, func(a, b rollout) int {
		return cmp.Or(b.time.Compare(a.time), strings.Compare(a.path, b.path))
	})
	var best entity.QuotaSnapshot
	for _, file := range files[:min(12, len(files))] {
		if ctx.Err() != nil {
			break
		}
		_, _ = sessionfiles.ReadEdgeLines(ctx, root, file.path, 0, activityTailBudget,
			func([]byte, bool) (bool, error) { return false, nil },
			func(line []byte, _ bool) (bool, error) {
				snapshot := quotaFromLogLine(line, now)
				if snapshot.Available() && snapshot.ObservedAt.After(best.ObservedAt) {
					best = snapshot
				}
				return true, nil
			})
	}
	return best
}

func quotaFromLogLine(line []byte, now time.Time) entity.QuotaSnapshot {
	type limits struct {
		ID                 string          `json:"limit_id"`
		PlanType           string          `json:"plan_type"`
		CapturedAt         json.RawMessage `json:"captured_at"`
		Primary, Secondary *quotaSnakeWindow
	}
	var record struct {
		Timestamp  string
		RateLimits *limits `json:"rate_limits"`
		Payload    struct {
			RateLimits *limits `json:"rate_limits"`
			Info       struct {
				RateLimits *limits `json:"rate_limits"`
			}
		}
	}
	if json.Unmarshal(line, &record) != nil {
		return entity.QuotaSnapshot{}
	}
	rate := cmp.Or(record.Payload.RateLimits, record.RateLimits, record.Payload.Info.RateLimits)
	if rate == nil || (rate.ID != "" && rate.ID != "codex") {
		return entity.QuotaSnapshot{}
	}
	at := timestamp(record.Timestamp)
	var captured string
	var epoch int64
	if json.Unmarshal(rate.CapturedAt, &captured) == nil {
		if value := timestamp(captured); !value.IsZero() {
			at = value
		}
	} else if json.Unmarshal(rate.CapturedAt, &epoch) == nil && epoch > 0 {
		at = time.Unix(epoch, 0)
	}
	if at.IsZero() || at.After(now) {
		return entity.QuotaSnapshot{}
	}
	return normalizeQuota(entity.QuotaSessionLog, at, rate.PlanType, rate.Primary.window(at), rate.Secondary.window(at))
}
