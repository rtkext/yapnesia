package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentSessionUsageUsesCumulativeDeltaWithoutCacheReads(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "sessions", "rollout-live.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	line := func(at time.Time, total, cached int) string {
		return fmt.Sprintf("{\"timestamp\":%q,\"type\":\"event_msg\",\"payload\":{\"type\":\"token_count\",\"info\":{\"total_token_usage\":{\"total_tokens\":%d,\"cached_input_tokens\":%d}}}}\n", at.Format(time.RFC3339Nano), total, cached)
	}
	write := func(path, id, body string) {
		t.Helper()
		log := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q}}\n", id) +
			"{\"type\":\"event_msg\",\"payload\":{\"type\":\"user_message\",\"message\":\"Review the change\"}}\n" + body
		if err := os.WriteFile(path, []byte(log), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "live", line(now.Add(-6*time.Minute), 500, 400)+line(now.Add(-time.Minute), 900, 600))
	write(filepath.Join(home, "sessions", "rollout-unmeasured.jsonl"), "unmeasured", line(now.Add(-30*time.Second), 400, 200))
	rows, err := NewSessionRepository(home).RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	for _, row := range rows {
		switch row.Session.Ref.ID {
		case "live":
			if row.TokensPerHour == nil || *row.TokensPerHour != 2400 || row.Session.Title != "Review the change" {
				t.Fatalf("live row=%+v", row)
			}
		case "unmeasured":
			if row.TokensPerHour != nil {
				t.Fatalf("one cumulative counter cannot establish rate: %+v", row)
			}
		default:
			t.Fatalf("unexpected session: %+v", row)
		}
	}
}
