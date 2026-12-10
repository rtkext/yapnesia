package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"yapnesia/internal/domain/entity"
)

type quotaRepository struct{ binary string }

const quotaMaxBytes = 1 << 20

type quotaOutput struct{ buf bytes.Buffer }

func (o *quotaOutput) Write(p []byte) (int, error) {
	if len(p) > quotaMaxBytes-o.buf.Len() {
		return 0, errors.New("Antigravity CLI quota output exceeds 1 MiB")
	}
	return o.buf.Write(p)
}

func (r quotaRepository) Read(ctx context.Context) (entity.QuotaSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	home, err := os.UserHomeDir()
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	cmd := exec.CommandContext(ctx, r.binary, "usage", "--json")
	cmd.Dir = home // Do not load settings from an arbitrary workspace.
	cmd.WaitDelay = time.Second
	var output quotaOutput
	cmd.Stdout = &output
	err = cmd.Run()
	if ctx.Err() != nil {
		return entity.QuotaSnapshot{}, ctx.Err()
	}
	if err != nil {
		return entity.QuotaSnapshot{}, fmt.Errorf("agy usage: %w", err)
	}
	return parseQuota(output.buf.Bytes())
}

func parseQuota(data []byte) (entity.QuotaSnapshot, error) {
	var response struct {
		Status  string `json:"status"`
		Command struct {
			Name string `json:"name"`
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Window    string   `json:"window"`
						Remaining *float64 `json:"remaining_fraction"`
						ResetTime string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(data, &response) != nil || response.Status != "SUCCESS" || response.Command.Name != "usage" {
		return entity.QuotaSnapshot{}, errors.New("Antigravity CLI did not return quota data")
	}

	snapshot := entity.QuotaSnapshot{ObservedAt: time.Now(), Source: entity.QuotaCLI}
	for _, rawGroup := range response.Command.Data.Groups {
		name := strings.TrimSpace(rawGroup.Name)
		if name == "" || strings.ContainsFunc(name, unicode.IsControl) {
			continue
		}
		group := entity.QuotaGroup{Name: name}
		for _, raw := range rawGroup.Buckets {
			var duration time.Duration
			var label string
			switch raw.Window {
			case "5h":
				duration, label = 5*time.Hour, "5h"
			case "weekly":
				duration, label = 7*24*time.Hour, "7d"
			default:
				continue
			}
			reset, _ := time.Parse(time.RFC3339, raw.ResetTime)
			window := &entity.QuotaWindow{Duration: duration, ResetsAt: reset}
			if raw.Remaining != nil && *raw.Remaining >= 0 && *raw.Remaining <= 1 {
				percent := *raw.Remaining * 100
				window.RemainingPercent = &percent
			}
			if window.RemainingPercent != nil || !reset.IsZero() {
				group.Buckets = append(group.Buckets, entity.QuotaBucket{Label: label, Window: window})
			}
		}
		if len(group.Buckets) > 0 {
			snapshot.Groups = append(snapshot.Groups, group)
		}
	}
	if len(snapshot.Groups) == 0 {
		return entity.QuotaSnapshot{}, errors.New("Antigravity CLI returned no usable quota windows")
	}
	return snapshot, nil
}
