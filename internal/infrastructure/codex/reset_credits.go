package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/httpclient"
)

const resetCreditsEndpoint = "https://chatgpt.com/backend-api/wham/rate-limit-reset-credits"

type resetCreditsCache struct {
	key     [sha256.Size]byte
	next    time.Time
	credits *entity.QuotaResetCredits
}

func (r *QuotaRepository) readResetCredits(ctx context.Context, credentials oauthCredentials, now time.Time) *entity.QuotaResetCredits {
	identity := "account:" + credentials.account
	if credentials.account == "" {
		identity = "token:" + credentials.token
	}
	key := sha256.Sum256([]byte(identity))

	r.resetMu.Lock()
	defer r.resetMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	if r.resetCache.key == key && now.Before(r.resetCache.next) {
		return r.resetCache.credits
	}
	r.resetCache = resetCreditsCache{key: key, next: now.Add(5 * time.Minute)}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := credentials.request(ctx, resetCreditsEndpoint)
	if err != nil {
		return nil
	}
	response, err := r.client.Do(req)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests {
		r.resetCache.next = httpclient.RetryAfter(response.Header.Get("Retry-After"), now, quotaRetryMin, true)
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, quotaMaxBytes+1))
	if err != nil || len(data) > quotaMaxBytes {
		return nil
	}
	credits := parseResetCredits(data, now)
	if credits != nil {
		r.resetCache.credits = credits
		r.resetCache.next = now.Add(10 * time.Minute)
		if expiry := credits.NextExpiresAt; !expiry.IsZero() && expiry.Before(r.resetCache.next) {
			r.resetCache.next = expiry
		}
	}
	return credits
}

func parseResetCredits(data []byte, now time.Time) *entity.QuotaResetCredits {
	var raw struct {
		Count   *int `json:"available_count"`
		Credits []struct {
			Status    string
			ExpiresAt string `json:"expires_at"`
		}
	}
	if json.Unmarshal(data, &raw) != nil || (raw.Count == nil && raw.Credits == nil) {
		return nil
	}
	out := &entity.QuotaResetCredits{}
	for _, credit := range raw.Credits {
		status := strings.ToLower(strings.TrimSpace(credit.Status))
		if status != "" && status != "available" {
			continue
		}
		expiry := timestamp(credit.ExpiresAt)
		if !expiry.IsZero() && !expiry.After(now) {
			continue
		}
		out.Available++
		if !expiry.IsZero() && (out.NextExpiresAt.IsZero() || expiry.Before(out.NextExpiresAt)) {
			out.NextExpiresAt = expiry
		}
	}
	if raw.Count != nil {
		if *raw.Count < 0 {
			return nil
		}
		out.Available = *raw.Count
	}
	if out.Available == 0 {
		out.NextExpiresAt = time.Time{}
	}
	return out
}
