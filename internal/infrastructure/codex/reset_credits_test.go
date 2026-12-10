package codex

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOAuthAddsAccountScopedResetCreditsWithoutMakingQuotaDependOnThem(t *testing.T) {
	r, _ := quotaFixture(t, http.StatusOK, "{\"rate_limit\":{\"primary_window\":{\"used_percent\":22,\"limit_window_seconds\":604800}}}")
	original := r.client.Transport
	resetRequests := 0
	early := time.Now().Add(time.Hour).Truncate(time.Second)
	later := early.Add(2 * time.Hour)
	r.client.Transport = quotaTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/backend-api/wham/rate-limit-reset-credits" {
			if req.Header.Get("ChatGPT-Account-Id") == "other-account" {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
					"{\"rate_limit\":{\"primary_window\":{\"used_percent\":30,\"limit_window_seconds\":604800}}}"))}, nil
			}
			return original.RoundTrip(req)
		}
		resetRequests++
		if req.Method != http.MethodGet || req.URL.Host != "chatgpt.com" ||
			req.Header.Get("Authorization") != "Bearer synthetic-token" {
			t.Fatal("incorrect reset-credit request")
		}
		switch req.Header.Get("ChatGPT-Account-Id") {
		case "synthetic-account":
			body := fmt.Sprintf("{\"available_count\":2,\"credits\":[{\"status\":\"available\",\"expires_at\":%q},{\"status\":\"redeemed\",\"expires_at\":%q},{\"status\":\"available\",\"expires_at\":%q},{\"status\":\"available\",\"expires_at\":%q}]}",
				later.Format(time.RFC3339), early.Add(-time.Minute).Format(time.RFC3339), early.Format(time.RFC3339), early.Add(-2*time.Hour).Format(time.RFC3339))
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		case "other-account":
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"900"}},
				Body: io.NopCloser(strings.NewReader("{}"))}, nil
		default:
			t.Fatal("reset-credit request has unexpected account")
			return nil, nil
		}
	})
	for range 2 {
		snapshot, err := r.Read(t.Context())
		if err != nil || snapshot.Weekly == nil || snapshot.ResetCredits == nil || snapshot.ResetCredits.Available != 2 ||
			!snapshot.ResetCredits.NextExpiresAt.Equal(early) {
			t.Fatalf("snapshot=%+v credits=%+v err=%v", snapshot, snapshot.ResetCredits, err)
		}
	}
	if resetRequests != 1 {
		t.Fatalf("expected cached credits, got %d requests", resetRequests)
	}
	if err := os.WriteFile(filepath.Join(r.home, "auth.json"), []byte("{\"tokens\":{\"access_token\":\"synthetic-token\",\"account_id\":\"other-account\"}}"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		snapshot, err := r.Read(t.Context())
		if err != nil || snapshot.Weekly == nil || snapshot.ResetCredits != nil {
			t.Fatalf("reset failure must not stop new account quota or expose old credits: %+v %v", snapshot, err)
		}
	}
	if resetRequests != 2 {
		t.Fatalf("reset-specific 429 did not stop the next credits request: %d", resetRequests)
	}
}

func TestResetCreditsParserKeepsExplicitZeroDistinctFromMissingData(t *testing.T) {
	now := time.Now()
	zero := parseResetCredits([]byte("{\"available_count\":0}"), now)
	if zero == nil || zero.Available != 0 || !zero.NextExpiresAt.IsZero() {
		t.Fatalf("known zero credits: %+v", zero)
	}
	for _, body := range []string{"{}", "{\"credits\":null}", "{\"available_count\":-1}", "invalid"} {
		if got := parseResetCredits([]byte(body), now); got != nil {
			t.Fatalf("unknown credits should stay unknown for %q: %+v", body, got)
		}
	}
}
