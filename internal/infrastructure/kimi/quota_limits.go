package kimi

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
)

const fiveHours = 5 * time.Hour
const weekly = 7 * 24 * time.Hour

func number(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	text := string(raw)
	if raw[0] == '"' && json.Unmarshal(raw, &text) != nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

type quotaDetail struct {
	Limit, Used, Remaining json.RawMessage
	ResetTime              string `json:"resetTime"`
	AltReset               string `json:"reset_time"`
}
type quotaRatio struct {
	Used     json.RawMessage `json:"used_ratio"`
	Reset    string          `json:"reset_time"`
	AltUsed  json.RawMessage `json:"usedRatio"`
	AltReset string          `json:"resetAt"`
}
type quotaPayload struct {
	Usage  quotaDetail
	Usages map[string]quotaRatio
	Limits []struct {
		Window struct {
			Duration json.RawMessage
			TimeUnit string `json:"timeUnit"`
			AltUnit  string `json:"time_unit"`
		}
		Detail quotaDetail
	}
}

func readReset(s ...string) time.Time {
	for _, v := range s {
		if t, e := time.Parse(time.RFC3339Nano, v); e == nil {
			return t
		}
	}
	return time.Time{}
}
func (d quotaDetail) window(duration time.Duration) *entity.QuotaWindow {
	limit, valid := number(d.Limit)
	if !valid || limit <= 0 {
		return nil
	}
	used, ok := number(d.Used)
	if !ok || used < 0 {
		rest, ok := number(d.Remaining)
		if !ok || rest < 0 || rest > limit {
			return nil
		}
		used = limit - rest
	}
	return remaining(duration, used/limit, readReset(d.ResetTime, d.AltReset))
}
func remaining(duration time.Duration, used float64, reset time.Time) *entity.QuotaWindow {
	p := 100 * (1 - min(1, used))
	return &entity.QuotaWindow{Duration: duration, RemainingPercent: &p, ResetsAt: reset}
}
func ratios(p quotaPayload, d time.Duration, keys ...string) *entity.QuotaWindow {
	for _, k := range keys {
		if ratio, ok := p.Usages[k]; ok {
			used, ok := number(ratio.Used)
			if !ok {
				used, ok = number(ratio.AltUsed)
			}
			if ok && used >= 0 {
				return remaining(d, used, readReset(ratio.Reset, ratio.AltReset))
			}
		}
	}
	return nil
}
func mergeWindow(ratio, counts *entity.QuotaWindow) *entity.QuotaWindow {
	if ratio == nil {
		return counts
	}
	if counts != nil && ratio.Duration == counts.Duration && !ratio.ResetsAt.IsZero() && !counts.ResetsAt.IsZero() &&
		ratio.ResetsAt.Sub(counts.ResetsAt).Abs() <= 2*time.Second && *counts.RemainingPercent < *ratio.RemainingPercent {
		return counts
	}
	return ratio
}
func normalizeQuota(data []byte) (entity.QuotaSnapshot, error) {
	var payload quotaPayload
	if json.Unmarshal(data, &payload) != nil {
		return entity.QuotaSnapshot{}, errors.New("invalid Kimi Code quota response")
	}
	var envelope struct {
		Code int
		Data struct {
			Kind  string
			Quota *quotaPayload
		}
	}
	if json.Unmarshal(data, &envelope) == nil && envelope.Data.Quota != nil {
		if envelope.Code != 0 || envelope.Data.Kind != "ok" {
			return entity.QuotaSnapshot{}, errors.New("Kimi Code quota unavailable")
		}
		payload = *envelope.Data.Quota
	}
	result := entity.QuotaSnapshot{
		FiveHour: ratios(payload, fiveHours, "limit_5h", "limit5h"),
		Weekly:   ratios(payload, weekly, "limit_7d", "limit7d"),
		// The named monthly pool is a billing cycle, not a fixed TTL.
		Monthly: ratios(payload, 0, "limit_month_total", "monthTotal"),
	}
	// Legacy responses used top-level usage for the weekly pool. Do not assign
	// a duration to that count when named pools are present without limit_7d.
	if result.Weekly != nil || len(payload.Usages) == 0 {
		result.Weekly = mergeWindow(result.Weekly, payload.Usage.window(weekly))
	}
	for _, limit := range payload.Limits {
		amount, ok := number(limit.Window.Duration)
		if !ok || amount <= 0 || amount > 604800 {
			continue
		}
		unit := limit.Window.TimeUnit
		if unit == "" {
			unit = limit.Window.AltUnit
		}
		var seconds float64
		switch unit {
		case "TIME_UNIT_SECOND":
			seconds = amount
		case "TIME_UNIT_MINUTE":
			seconds = amount * 60
		case "TIME_UNIT_HOUR":
			seconds = amount * 3600
		case "TIME_UNIT_DAY":
			seconds = amount * 86400
		}
		switch seconds {
		case 18000:
			result.FiveHour = mergeWindow(result.FiveHour, limit.Detail.window(fiveHours))
		case 604800:
			result.Weekly = mergeWindow(result.Weekly, limit.Detail.window(weekly))
		}
	}
	if !result.Available() {
		return result, errors.New("Kimi Code did not report a supported quota window")
	}
	return result, nil
}
