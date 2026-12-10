package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/httpclient"
	"yapnesia/internal/infrastructure/sessionfiles"
)

const (
	quotaEndpoint = "https://chatgpt.com/backend-api/wham/usage"
	quotaMaxBytes = 1 << 20
	quotaRetryMin = 5 * time.Minute
)

var errQuotaUnavailable = errors.New("Codex returned no usable quota windows")

type quotaThrottled struct{ until time.Time }

func (e quotaThrottled) Error() string {
	return "Codex rate-limited quota checks; retry after " + e.until.Local().Format("15:04")
}

type QuotaRepository struct {
	home   string
	binary string
	client http.Client

	mu         sync.Mutex
	retryUntil time.Time
	resetMu    sync.Mutex
	resetCache resetCreditsCache
}

func NewQuotaRepository(home string) *QuotaRepository {
	return &QuotaRepository{home: home, binary: "codex", client: httpclient.NewNoRedirect(8 * time.Second)}
}

func (r *QuotaRepository) Read(ctx context.Context) (entity.QuotaSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return entity.QuotaSnapshot{}, err
	}
	snapshot, liveErr := r.readOAuth(ctx)
	if liveErr == nil {
		return snapshot, nil
	}
	if err := ctx.Err(); err != nil {
		return entity.QuotaSnapshot{}, err
	}
	var throttle quotaThrottled
	if !errors.As(liveErr, &throttle) {
		snapshot, rpcErr := readAppServerQuota(ctx, r.binary, r.home)
		if rpcErr == nil {
			return snapshot, nil
		}
		liveErr = errors.Join(liveErr, rpcErr)
	}
	if err := ctx.Err(); err != nil {
		return entity.QuotaSnapshot{}, err
	}
	historical := readLogQuota(ctx, r.home, time.Now())
	if err := ctx.Err(); err != nil {
		return entity.QuotaSnapshot{}, err
	}
	return historical, liveErr
}

type oauthCredentials struct{ token, account string }

func (c oauthCredentials) request(ctx context.Context, endpoint string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "yapnesia")
	if c.account != "" {
		req.Header.Set("ChatGPT-Account-Id", c.account)
	}
	return req, nil
}

func (c oauthCredentials) matches(current oauthCredentials) bool {
	return current.token != "" && current.account == c.account &&
		(c.account != "" || current.token == c.token)
}

func readQuotaCredentials(ctx context.Context, home string) oauthCredentials {
	root, err := os.OpenRoot(home)
	if err != nil {
		return oauthCredentials{}
	}
	defer root.Close()
	var data bytes.Buffer
	info, err := sessionfiles.ReadPrefixLines(ctx, root, "auth.json", quotaMaxBytes, func(line []byte, terminated bool) (bool, error) {
		data.Write(line)
		if terminated {
			data.WriteByte('\n')
		}
		return true, nil
	})
	if err != nil || info.Size() > quotaMaxBytes {
		return oauthCredentials{}
	}
	var auth struct {
		Account string `json:"account_id"`
		Tokens  struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data.Bytes(), &auth) != nil {
		return oauthCredentials{}
	}
	account := strings.TrimSpace(auth.Account)
	if account == "" {
		account = strings.TrimSpace(auth.Tokens.Account)
	}
	return oauthCredentials{token: strings.TrimSpace(auth.Tokens.Access), account: account}
}

func (r *QuotaRepository) readOAuth(ctx context.Context) (entity.QuotaSnapshot, error) {
	r.mu.Lock()
	until := r.retryUntil
	r.mu.Unlock()
	if time.Now().Before(until) {
		return entity.QuotaSnapshot{}, quotaThrottled{until}
	}
	credentials := readQuotaCredentials(ctx, r.home)
	if credentials.token == "" {
		return entity.QuotaSnapshot{}, errors.New("Codex OAuth sign-in unavailable")
	}
	req, err := credentials.request(ctx, quotaEndpoint)
	if err != nil {
		return entity.QuotaSnapshot{}, errors.New("could not create Codex usage request")
	}
	response, err := r.client.Do(req)
	if err != nil {
		return entity.QuotaSnapshot{}, errors.New("Codex OAuth usage request failed")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests {
		now := time.Now()
		until := httpclient.RetryAfter(response.Header.Get("Retry-After"), now, quotaRetryMin, true)
		r.mu.Lock()
		if until.After(r.retryUntil) {
			r.retryUntil = until
		}
		r.mu.Unlock()
		return entity.QuotaSnapshot{}, quotaThrottled{until}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return entity.QuotaSnapshot{}, fmt.Errorf("Codex OAuth usage returned HTTP %d", response.StatusCode)
	}
	var usage struct {
		PlanType  string `json:"plan_type"`
		RateLimit struct {
			Primary   *quotaSnakeWindow `json:"primary_window"`
			Secondary *quotaSnakeWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, quotaMaxBytes+1))
	if err != nil || len(data) > quotaMaxBytes || json.Unmarshal(data, &usage) != nil {
		return entity.QuotaSnapshot{}, errors.New("invalid Codex OAuth usage response")
	}
	if !credentials.matches(readQuotaCredentials(ctx, r.home)) {
		return entity.QuotaSnapshot{}, errors.New("Codex account changed during quota refresh")
	}
	now := time.Now()
	snapshot := normalizeQuota(entity.QuotaOAuth, now, usage.PlanType, usage.RateLimit.Primary.window(now), usage.RateLimit.Secondary.window(now))
	if !snapshot.Available() {
		return entity.QuotaSnapshot{}, errQuotaUnavailable
	}
	snapshot.ResetCredits = r.readResetCredits(ctx, credentials, now)
	if !credentials.matches(readQuotaCredentials(ctx, r.home)) {
		return entity.QuotaSnapshot{}, errors.New("Codex account changed during quota refresh")
	}
	return snapshot, nil
}
