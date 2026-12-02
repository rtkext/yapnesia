package codex

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ass/internal/domain/entity"
)

type quotaTransport func(*http.Request) (*http.Response, error)

func (f quotaTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func quotaFixture(t *testing.T, status int, body string) (*QuotaRepository, *int) {
	t.Helper()
	home := t.TempDir()
	data := `{"tokens":{"access_token":"synthetic-token","account_id":"synthetic-account"}}`
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewQuotaRepository(home)
	calls := 0
	r.client.Transport = quotaTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.URL.String() != "https://chatgpt.com/backend-api/wham/usage" ||
			req.Header.Get("Authorization") != "Bearer synthetic-token" || req.Header.Get("ChatGPT-Account-Id") != "synthetic-account" {
			t.Error("unexpected OAuth usage request")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	return r, &calls
}

func TestQuotaPrefersOAuthAndRoutesAWeeklyPrimaryWindow(t *testing.T) {
	r, calls := quotaFixture(t, http.StatusOK, `{"rate_limit":{"primary_window":{"used_percent":100,"limit_window_seconds":604800,"reset_at":1796313600}}}`)
	got, err := r.Read(t.Context())
	if err != nil || *calls != 1 || got.Source != entity.QuotaOAuth || got.FiveHour != nil ||
		got.Weekly == nil || got.Weekly.RemainingPercent == nil || *got.Weekly.RemainingPercent != 0 ||
		got.Weekly.ResetsAt.Unix() != 1796313600 {
		t.Fatalf("weekly-only OAuth quota = %+v, %v", got, err)
	}
}

func TestQuotaFallsBackToAppServerAfterOAuthFailure(t *testing.T) {
	r, _ := quotaFixture(t, http.StatusUnauthorized, `{}`)
	fakeCodex(t, `
IFS= read -r request || exit 1
case "$request" in *'"initialize"'*) ;; *) exit 2 ;; esac
printf '%s\n' '{"method":"noise","params":{}}' '{"id":1,"result":{}}'
IFS= read -r request || exit 3
case "$request" in *'"initialized"'*) ;; *) exit 4 ;; esac
IFS= read -r request || exit 5
case "$request" in *'"account/rateLimits/read"'*) ;; *) exit 6 ;; esac
printf '%s\n' '{"id":2,"result":{"rateLimits":{"secondary":{"usedPercent":25,"windowDurationMins":300}}}}'
`)
	got, err := r.Read(t.Context())
	if err != nil || got.Source != entity.QuotaAppServer || got.Weekly != nil ||
		got.FiveHour == nil || got.FiveHour.RemainingPercent == nil || *got.FiveHour.RemainingPercent != 75 {
		t.Fatalf("RPC quota = %+v, %v", got, err)
	}
}

func TestQuotaRateLimitUsesOnlyHistoricalFallbackUntilRetry(t *testing.T) {
	r, calls := quotaFixture(t, http.StatusTooManyRequests, `{}`)
	fakeCodex(t, `printf 'unexpected' > "$CODEX_HOME/rpc-started"`)
	now := time.Now().Truncate(time.Second)
	dir := filepath.Join(r.home, "sessions", now.Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	log := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":40,"window_minutes":300,"resets_at":%d}}}}`,
		now.Add(-time.Minute).Format(time.RFC3339), now.Add(time.Hour).Unix()) + "\n" + `{"type":"unfinished"`
	if err := os.WriteFile(filepath.Join(dir, "rollout-fixture.jsonl"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := r.Read(t.Context())
		if err == nil || got.Source != entity.QuotaSessionLog || !got.ObservedAt.Equal(now.Add(-time.Minute)) ||
			got.FiveHour == nil || got.FiveHour.RemainingPercent == nil || *got.FiveHour.RemainingPercent != 60 {
			t.Fatalf("historical fallback after 429 = %+v, %v", got, err)
		}
	}
	if *calls != 1 {
		t.Fatalf("429 cooldown allowed another OAuth request: %d", *calls)
	}
	if _, err := os.Stat(filepath.Join(r.home, "rpc-started")); !os.IsNotExist(err) {
		t.Fatalf("app-server ran despite 429: %v", err)
	}
}

func TestHistoricalQuotaUsesCapturedTimeForRelativeReset(t *testing.T) {
	line := []byte(`{"timestamp":"2026-12-02T10:00:00Z","payload":{"rate_limits":{"captured_at":"2026-12-02T09:55:00Z","primary":{"remaining_percent":20,"window_minutes":300,"resets_in_seconds":600}}}}`)
	captured := time.Date(2026, 12, 2, 9, 55, 0, 0, time.UTC)
	got := quotaFromLogLine(line, captured.Add(time.Hour))
	if !got.ObservedAt.Equal(captured) || got.FiveHour == nil ||
		got.FiveHour.RemainingPercent == nil || *got.FiveHour.RemainingPercent != 20 ||
		!got.FiveHour.ResetsAt.Equal(captured.Add(10*time.Minute)) {
		t.Fatalf("historical quota did not use the reported measurement time: %+v", got)
	}
}

func fakeCodex(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake Codex uses a POSIX script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}
