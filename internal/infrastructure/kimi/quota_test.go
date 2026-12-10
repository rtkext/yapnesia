package kimi

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestQuotaKeyPrecedesOAuthAndReconcilesWindows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_API_KEY", "fixture-key")
	t.Setenv("KIMI_CODE_BASE_URL", "https://api.kimi.ai/coding/v1")
	r := NewQuotaRepository(home)
	r.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != "https://api.kimi.ai/coding/v1/usages" || req.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Fatal("wrong request")
		}
		return response(200, `{"usages":{"limit_5h":{"used_ratio":0,"reset_time":"2026-12-03T00:00:00Z"},"limit_month_total":{"used_ratio":0.4}},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","used":"100","resetTime":"2026-12-03T00:00:01Z"}}]}`), nil
	})
	q, err := r.Read(t.Context())
	if err != nil || q.FiveHour == nil || q.FiveHour.RemainingPercent == nil || *q.FiveHour.RemainingPercent != 0 || q.Weekly != nil {
		t.Fatalf("quota=%+v err=%v", q, err)
	}
}
func TestQuotaRetriesOnlyWithReplacementToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_API_KEY", "")
	t.Setenv("KIMI_CODE_BASE_URL", "")
	put(t, home, "config.toml", `[providers."managed:kimi-code"]
base_url = "https://api.kimi.ai/coding/v1"
[providers."managed:kimi-code".oauth]
key = "oauth/kimi-code-env-fixture"
`)
	const credential = "credentials/kimi-code-env-fixture.json"
	put(t, home, credential, `{"access_token":"old"}`)
	r := NewQuotaRepository(home)
	calls := 0
	r.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "api.kimi.ai" {
			t.Fatal("wrong region")
		}
		if calls == 1 {
			if req.Header.Get("Authorization") != "Bearer old" {
				t.Fatal("wrong first token")
			}
			put(t, home, credential, `{"access_token":"new"}`)
			return response(401, ""), nil
		}
		if req.Header.Get("Authorization") != "Bearer new" {
			t.Fatal("wrong replacement token")
		}
		return response(200, `{"usages":{"limit_7d":{"used_ratio":"0.25","reset_time":"2026-12-09T00:00:00Z"}}}`), nil
	})
	q, err := r.Read(t.Context())
	if err != nil || calls != 2 || q.Weekly == nil || *q.Weekly.RemainingPercent != 75 {
		t.Fatalf("calls=%d quota=%+v err=%v", calls, q, err)
	}
}

func TestQuotaDoesNotRetryRejectedCredentialUntilItChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_API_KEY", "")
	t.Setenv("KIMI_CODE_BASE_URL", "")
	put(t, home, "credentials/kimi-code.json", `{"access_token":"rejected","refresh_token":"must-not-be-used"}`)
	r := NewQuotaRepository(home)
	calls := 0
	r.client.Transport = transport(func(req *http.Request) (*http.Response, error) { calls++; return response(401, ""), nil })
	for range 2 {
		if _, err := r.Read(t.Context()); err == nil {
			t.Fatal("expected authorization failure")
		}
	}
	if calls != 1 {
		t.Fatalf("same rejected token was sent %d times", calls)
	}
	put(t, home, "credentials/kimi-code.json", `{"access_token":"replacement"}`)
	if _, err := r.Read(t.Context()); err == nil || calls != 2 {
		t.Fatalf("replacement not tried: calls=%d err=%v", calls, err)
	}
}

func TestQuotaRefusesCustomHost(t *testing.T) {
	t.Setenv("KIMI_CODE_API_KEY", "fixture-key")
	t.Setenv("KIMI_CODE_BASE_URL", "https://invalid.example/coding/v1")
	r := NewQuotaRepository(t.TempDir())
	r.client.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("sent quota credentials to a custom host")
		return nil, nil
	})
	if _, err := r.Read(t.Context()); err == nil {
		t.Fatal("custom host allowed")
	}
}

func TestQuotaHonorsRateLimit(t *testing.T) {
	t.Setenv("KIMI_CODE_API_KEY", "fixture-key")
	t.Setenv("KIMI_CODE_BASE_URL", "")
	for _, tc := range []struct {
		header string
		delay  time.Duration
	}{
		{"600", 10 * time.Minute},
		{" 600 ", time.Minute},
	} {
		t.Run(tc.header, func(t *testing.T) {
			r := NewQuotaRepository(t.TempDir())
			if r.client.Timeout != 8*time.Second {
				t.Fatalf("Kimi usage timeout = %s; want 8s", r.client.Timeout)
			}
			calls := 0
			r.client.Transport = transport(func(*http.Request) (*http.Response, error) {
				calls++
				res := response(429, "")
				res.Header.Set("Retry-After", tc.header)
				return res, nil
			})
			before := time.Now()
			for range 2 {
				if _, err := r.Read(t.Context()); err == nil {
					t.Fatal("expected throttle")
				}
			}
			if calls != 1 || r.retryUntil.Before(before.Add(tc.delay)) || r.retryUntil.After(time.Now().Add(tc.delay)) {
				t.Fatalf("calls=%d deadline=%s; want one request and %s cooldown", calls, r.retryUntil, tc.delay)
			}
		})
	}
}

func TestKimiMonthlyQuotaDoesNotInventAWeeklyWindow(t *testing.T) {
	q, err := normalizeQuota([]byte(`{"usage":{"limit":"100","remaining":"74"},"usages":{"limit_month_total":{"used_ratio":"0.75","reset_time":"2026-12-26T00:00:00Z"},"limit_month_code":{"used_ratio":0.1}}}`))
	if err != nil || !q.Available() || q.Weekly != nil || q.FiveHour != nil || q.Monthly == nil || q.Monthly.RemainingPercent == nil || *q.Monthly.RemainingPercent != 25 || q.Monthly.ResetsAt.Format(time.RFC3339) != "2026-12-26T00:00:00Z" {
		t.Fatalf("monthly quota = %+v, %v", q, err)
	}
}
