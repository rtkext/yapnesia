package openrouter

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestManagementKeyReadsOnlyAccountCredits(t *testing.T) {
	const secret = "fixture-management-key"
	for _, tc := range []struct {
		name, body string
		status     int
		want       *float64
	}{
		{"positive", `{"data":{"total_credits":100.5,"total_usage":25.75}}`, 200, num(74.75)},
		{"zero", `{"data":{"total_credits":0,"total_usage":0}}`, 200, num(0)},
		{"negative", `{"data":{"total_credits":25.75,"total_usage":100.5}}`, 200, num(-74.75)},
		{"missing usage", `{"data":{"total_credits":0}}`, 200, nil},
		{"null credits", `{"data":{"total_credits":null,"total_usage":0}}`, 200, nil},
		{"overflow", `{"data":{"total_credits":1e308,"total_usage":-1e308}}`, 200, nil},
		{"forbidden", secret, 403, nil},
		{"redirected", "", 302, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFundsRepository(entity.OpenRouterManagementKey, secret)
			calls := 0
			r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.String() != "https://openrouter.ai/api/v1/credits" ||
					req.Header.Get("Authorization") != "Bearer "+secret {
					t.Fatal("management key must be sent only to the OpenRouter credits endpoint")
				}
				return &http.Response{StatusCode: tc.status,
					Header: http.Header{"Location": {"https://elsewhere.example/key"}},
					Body:   io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			got, err := r.Read(t.Context())
			if calls != 1 || r.Kind() != entity.OpenRouterManagementKey {
				t.Fatalf("kind=%v requests=%d; want one management request", r.Kind(), calls)
			}
			if tc.want == nil {
				if err == nil || strings.Contains(err.Error(), secret) {
					t.Fatal("invalid credits must produce a redacted error")
				}
			} else if err != nil || got.RemainingUSD == nil || *got.RemainingUSD != *tc.want || got.ResetPeriod != "" {
				t.Fatalf("account funds=%+v err=%v; want %v USD and no reset", got, err, *tc.want)
			}
		})
	}
}

func TestReadKeyBudgetDistinguishesZeroNoCapAndMissingData(t *testing.T) {
	for _, tc := range []struct {
		name, body, reset string
		want              *float64
		invalid           bool
	}{
		{"capped", "{\"data\":{\"limit\":100,\"limit_remaining\":74.5,\"limit_reset\":\"monthly\"}}", "monthly", num(74.5), false},
		{"exhausted", "{\"data\":{\"limit\":100,\"limit_remaining\":0}}", "", num(0), false},
		{"negative retained", "{\"data\":{\"limit\":10,\"limit_remaining\":-0.25}}", "", num(-0.25), false},
		{"uncapped", "{\"data\":{\"limit\":null,\"limit_remaining\":null}}", "", nil, false},
		{"missing fields", "{\"data\":{}}", "", nil, true},
		{"inconsistent", "{\"data\":{\"limit\":10,\"limit_remaining\":null}}", "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFundsRepository(entity.OpenRouterAPIKey, "fake-key")
			r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.String() != "https://openrouter.ai/api/v1/key" ||
					req.Header.Get("Authorization") != "Bearer fake-key" {
					t.Fatal("expected the fixed read-only key endpoint")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			got, err := r.Read(t.Context())
			if tc.invalid {
				if err == nil {
					t.Fatalf("expected invalid response, got %+v", got)
				}
				return
			}
			if err != nil || got.ResetPeriod != tc.reset || (got.RemainingUSD == nil) != (tc.want == nil) ||
				(tc.want != nil && *got.RemainingUSD != *tc.want) {
				t.Fatalf("budget=%+v err=%v", got, err)
			}
		})
	}
}

func TestReadKeyBudgetSkipsUnconfiguredAndBacksOffOn429(t *testing.T) {
	for _, key := range []string{"", "fake-key"} {
		r := newFundsRepository(entity.OpenRouterAPIKey, key)
		var calls int
		r.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusTooManyRequests,
				Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		before := time.Now()
		for range 2 {
			if _, err := r.Read(t.Context()); err == nil {
				t.Fatal("expected unavailable")
			}
		}
		if key == "" && calls != 0 || key != "" && calls != 1 {
			t.Fatalf("unexpected requests: %d", calls)
		}
		if key != "" && (r.retryAfter.Before(before.Add(time.Minute)) || r.retryAfter.After(time.Now().Add(time.Minute))) {
			t.Fatalf("missing Retry-After should use a one-minute cooldown; got %s", r.retryAfter.Sub(before))
		}
	}
}

func TestKeyBudgetRequestDoesNotFollowRedirects(t *testing.T) {
	r := newFundsRepository(entity.OpenRouterAPIKey, "fake-key")
	calls := 0
	r.client.Transport = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": {"https://elsewhere.example/key"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	if _, err := r.Read(t.Context()); err == nil || calls != 1 {
		t.Fatalf("redirect should be refused: calls=%d err=%v", calls, err)
	}
	if r.client.Timeout != 3*time.Second {
		t.Fatalf("OpenRouter request timeout = %s; want 3s", r.client.Timeout)
	}
}

func TestConcurrent429CannotShortenKeyBudgetCooldown(t *testing.T) {
	r := newFundsRepository(entity.OpenRouterAPIKey, "fake-key")
	firstStarted, releaseFirst := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	want := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Second)
	r.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		header := make(http.Header)
		if calls.Add(1) == 1 {
			close(firstStarted)
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-releaseFirst:
			}
		} else {
			header.Set("Retry-After", want.Format(http.TimeFormat))
		}
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: header,
			Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	first := make(chan error, 1)
	go func() {
		_, err := r.Read(t.Context())
		first <- err
	}()
	select {
	case <-firstStarted:
	case err := <-first:
		t.Fatalf("first read returned before making a request: %v", err)
	}
	_, secondErr := r.Read(t.Context())
	close(releaseFirst)
	firstErr := <-first
	if firstErr == nil || secondErr == nil || !r.retryAfter.Equal(want) {
		t.Fatalf("concurrent responses: first=%v second=%v retry=%s; want retry %s", firstErr, secondErr, r.retryAfter, want)
	}
}

func num(x float64) *float64 { return &x }
