package kimi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/httpclient"

	"github.com/BurntSushi/toml"
)

const defaultUsageBase = "https://api.kimi.com/coding/v1"
const globalUsageBase = "https://api.kimi.ai/coding/v1"

var errQuotaUnauthorized = errors.New("Kimi Code rejected the credentials (HTTP 401)")

type QuotaRepository struct {
	home       string
	client     http.Client
	mu         sync.Mutex
	retryUntil time.Time
	rejected   credentialFingerprint
}

func NewQuotaRepository(home string) *QuotaRepository {
	return &QuotaRepository{home: home, client: httpclient.NewNoRedirect(8 * time.Second)}
}

type quotaCredential struct {
	token, base string
	source      entity.QuotaSource
}

type credentialFingerprint struct {
	base string
	key  [sha256.Size]byte
}

type managedConfig struct {
	BaseURL string `toml:"base_url"`
	OAuth   struct {
		Key, Storage string
		Host         string `toml:"oauth_host"`
	}
}

func officialUsageBase(base string) bool { return base == defaultUsageBase || base == globalUsageBase }

func (r *QuotaRepository) credential(ctx context.Context) (quotaCredential, error) {
	key := strings.TrimSpace(os.Getenv("KIMI_CODE_API_KEY"))
	override := strings.TrimRight(strings.TrimSpace(os.Getenv("KIMI_CODE_BASE_URL")), "/")
	if key != "" && officialUsageBase(override) {
		return quotaCredential{token: key, base: override, source: entity.QuotaAPIKey}, nil
	}
	root, err := os.OpenRoot(r.home)
	if err == nil {
		defer root.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return quotaCredential{}, err
	}
	var config struct{ Providers map[string]managedConfig }
	if root != nil {
		raw, err := readSmall(ctx, root, "config.toml")
		if err == nil {
			if _, err = toml.Decode(string(raw), &config); err != nil {
				return quotaCredential{}, errors.New("cannot parse Kimi Code configuration")
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return quotaCredential{}, err
		}
	}
	managed := config.Providers["managed:kimi-code"]
	configured := strings.TrimRight(strings.TrimSpace(managed.BaseURL), "/")
	if configured == "" {
		configured = defaultUsageBase
	}
	base := configured
	if override != "" {
		base = override
	}
	if !officialUsageBase(base) {
		return quotaCredential{}, errors.New("Kimi Code quota requires an official regional endpoint")
	}
	if key != "" {
		return quotaCredential{token: key, base: base, source: entity.QuotaAPIKey}, nil
	}
	if root == nil {
		return quotaCredential{}, errors.New("sign in to Kimi Code or set KIMI_CODE_API_KEY")
	}
	if base != configured {
		return quotaCredential{}, errors.New("Kimi Code credentials belong to another region; use an explicit API key")
	}
	if managed.OAuth.Storage != "" && managed.OAuth.Storage != "file" {
		return quotaCredential{}, errors.New("Kimi Code OAuth storage is not a local file; use an explicit API key")
	}
	if host := strings.TrimRight(strings.TrimSpace(managed.OAuth.Host), "/"); host != "" {
		expected := "https://auth.kimi.com"
		if base == globalUsageBase {
			expected = "https://auth.kimi.ai"
		}
		if host != expected {
			return quotaCredential{}, errors.New("Kimi Code OAuth host does not match the usage region")
		}
	}
	slots := []string{"kimi-code", "managed:kimi-code"}
	if managed.OAuth.Key != "" {
		slot, ok := strings.CutPrefix(managed.OAuth.Key, "oauth/")
		if !ok || slot == "" || !fs.ValidPath(slot) || strings.ContainsAny(slot, "/\\") {
			return quotaCredential{}, errors.New("invalid Kimi Code OAuth credential slot")
		}
		slots = []string{slot}
	}
	for _, slot := range slots {
		raw, err := readSmall(ctx, root, "credentials/"+slot+".json")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return quotaCredential{}, err
		}
		var token struct {
			Access    string          `json:"access_token"`
			AltAccess string          `json:"accessToken"`
			Expiry    json.RawMessage `json:"expires_at"`
			AltExpiry json.RawMessage `json:"expiresAt"`
		}
		if json.Unmarshal(raw, &token) != nil {
			return quotaCredential{}, errors.New("cannot parse Kimi Code credentials")
		}
		access := strings.TrimSpace(token.Access)
		if access == "" {
			access = strings.TrimSpace(token.AltAccess)
		}
		expiry, ok := number(token.Expiry)
		if !ok {
			expiry, ok = number(token.AltExpiry)
		}
		if ok && kimiTime(int64(expiry)).Before(time.Now().Add(time.Minute)) {
			return quotaCredential{}, errors.New("Kimi Code OAuth token expired; waiting for Kimi to renew it")
		}
		if access != "" {
			return quotaCredential{access, base, entity.QuotaOAuth}, nil
		}
	}
	return quotaCredential{}, errors.New("sign in to Kimi Code or set KIMI_CODE_API_KEY")
}

func (r *QuotaRepository) Read(ctx context.Context) (entity.QuotaSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return entity.QuotaSnapshot{}, err
	}
	r.mu.Lock()
	until := r.retryUntil
	r.mu.Unlock()
	if time.Now().Before(until) {
		return entity.QuotaSnapshot{}, fmt.Errorf("Kimi Code usage rate limited until %s", until.Local().Format("15:04"))
	}
	cred, err := r.credential(ctx)
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	q, err := r.fetch(ctx, cred)
	if errors.Is(err, errQuotaUnauthorized) && cred.source == entity.QuotaOAuth && ctx.Err() == nil {
		fresh, lookupErr := r.credential(ctx)
		if lookupErr == nil && fresh.source == cred.source && fresh.base == cred.base && fresh.token != cred.token {
			return r.fetch(ctx, fresh)
		}
	}
	return q, err
}

func (r *QuotaRepository) fetch(ctx context.Context, cred quotaCredential) (entity.QuotaSnapshot, error) {
	fingerprint := credentialFingerprint{base: cred.base, key: sha256.Sum256([]byte(cred.token))}
	r.mu.Lock()
	rejected := r.rejected == fingerprint
	r.mu.Unlock()
	if rejected {
		return entity.QuotaSnapshot{}, errQuotaUnauthorized
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cred.base+"/usages", nil)
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	req.Header.Set("Authorization", "Bearer "+cred.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "yapnesia")
	res, err := r.client.Do(req)
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		r.mu.Lock()
		r.rejected = fingerprint
		r.mu.Unlock()
		return entity.QuotaSnapshot{}, errQuotaUnauthorized
	case http.StatusTooManyRequests:
		now := time.Now()
		until := httpclient.RetryAfter(res.Header.Get("Retry-After"), now, time.Minute, false)
		r.mu.Lock()
		if until.After(r.retryUntil) {
			r.retryUntil = until
		}
		r.mu.Unlock()
		return entity.QuotaSnapshot{}, fmt.Errorf("Kimi Code usage rate limited until %s", until.Local().Format("15:04"))
	case http.StatusOK:
	default:
		return entity.QuotaSnapshot{}, fmt.Errorf("Kimi Code usage returned HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, smallFileLimit+1))
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	if len(data) > smallFileLimit {
		return entity.QuotaSnapshot{}, errors.New("Kimi Code quota response too large")
	}
	q, err := normalizeQuota(data)
	if err != nil {
		return entity.QuotaSnapshot{}, err
	}
	q.ObservedAt, q.Source = time.Now(), cred.source
	return q, nil
}
