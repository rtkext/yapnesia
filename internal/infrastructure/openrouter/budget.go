package openrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/httpclient"
)

const (
	budgetEndpoint        = "https://openrouter.ai/api/v1/key"
	creditsEndpoint       = "https://openrouter.ai/api/v1/credits"
	maxFundsResponseBytes = 64 << 10
)

type fundsRepository struct {
	kind   entity.OpenRouterKeyKind
	key    string
	client http.Client

	mu         sync.Mutex
	retryAfter time.Time
}

func newFundsRepository(kind entity.OpenRouterKeyKind, key string) *fundsRepository {
	return &fundsRepository{
		kind:   kind,
		key:    strings.TrimSpace(key),
		client: httpclient.NewNoRedirect(3 * time.Second),
	}
}

func (r *fundsRepository) Kind() entity.OpenRouterKeyKind {
	if r.key == "" {
		return entity.OpenRouterKeyNone
	}
	return r.kind
}

func (r *fundsRepository) Read(ctx context.Context) (entity.OpenRouterFunds, error) {
	if ctx.Err() != nil {
		return entity.OpenRouterFunds{}, ctx.Err()
	}
	var endpoint string
	parse := parseBudget
	switch r.Kind() {
	case entity.OpenRouterAPIKey:
		endpoint = budgetEndpoint
	case entity.OpenRouterManagementKey:
		endpoint, parse = creditsEndpoint, parseCredits
	default:
		return entity.OpenRouterFunds{}, errors.New("OpenRouter key is not configured")
	}
	r.mu.Lock()
	until := r.retryAfter
	r.mu.Unlock()
	if time.Now().Before(until) {
		return entity.OpenRouterFunds{}, errors.New("OpenRouter billing refresh is throttled")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return entity.OpenRouterFunds{}, errors.New("could not create OpenRouter billing request")
	}
	req.Header.Set("Authorization", "Bearer "+r.key)
	req.Header.Set("Accept", "application/json")
	response, err := r.client.Do(req)
	if err != nil {
		return entity.OpenRouterFunds{}, errors.New("OpenRouter billing request failed")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests {
		r.mu.Lock()
		until := httpclient.RetryAfter(response.Header.Get("Retry-After"), time.Now(), time.Minute, true)
		if until.After(r.retryAfter) {
			r.retryAfter = until
		}
		r.mu.Unlock()
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return entity.OpenRouterFunds{}, fmt.Errorf("OpenRouter billing returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxFundsResponseBytes+1))
	if err != nil || len(body) > maxFundsResponseBytes {
		return entity.OpenRouterFunds{}, errors.New("invalid OpenRouter billing response")
	}
	return parse(body)
}

func parseBudget(body []byte) (entity.OpenRouterFunds, error) {
	var raw struct {
		Data struct {
			Limit     json.RawMessage
			Remaining json.RawMessage `json:"limit_remaining"`
			Reset     string          `json:"limit_reset"`
		}
	}
	invalid := errors.New("invalid OpenRouter key budget response")
	if json.Unmarshal(body, &raw) != nil {
		return entity.OpenRouterFunds{}, invalid
	}
	var limit, remaining *float64
	if json.Unmarshal(raw.Data.Limit, &limit) != nil || json.Unmarshal(raw.Data.Remaining, &remaining) != nil ||
		(limit == nil) != (remaining == nil) || (limit != nil && *limit < 0) {
		return entity.OpenRouterFunds{}, invalid
	}
	budget := entity.OpenRouterFunds{RemainingUSD: remaining}
	if remaining != nil {
		switch raw.Data.Reset {
		case "daily", "weekly", "monthly":
			budget.ResetPeriod = raw.Data.Reset
		}
	}
	return budget, nil
}

func parseCredits(body []byte) (entity.OpenRouterFunds, error) {
	var raw struct {
		Data struct {
			Credits *float64 `json:"total_credits"`
			Usage   *float64 `json:"total_usage"`
		}
	}
	invalid := errors.New("invalid OpenRouter account balance response")
	if json.Unmarshal(body, &raw) != nil || raw.Data.Credits == nil || raw.Data.Usage == nil {
		return entity.OpenRouterFunds{}, invalid
	}
	remaining := *raw.Data.Credits - *raw.Data.Usage
	if math.IsInf(remaining, 0) {
		return entity.OpenRouterFunds{}, invalid
	}
	return entity.OpenRouterFunds{RemainingUSD: &remaining}, nil
}
