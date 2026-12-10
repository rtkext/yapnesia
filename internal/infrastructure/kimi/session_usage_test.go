package kimi

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentSessionUsageCountsWireUsageRecordsOnce(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "workspace", "s")
	wire := filepath.Join(dir, "agents", "main", "wire.jsonl")
	if err := os.MkdirAll(filepath.Dir(wire), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "session_index.jsonl"), fmt.Sprintf("{\"sessionId\":\"s\",\"sessionDir\":%q}\n", dir))
	write(filepath.Join(dir, "state.json"), "{\"title\":\"Current work\"}")
	now := time.Now()
	usage := func(at time.Time) string {
		return fmt.Sprintf("{\"type\":\"usage.record\",\"time\":%d,\"agentId\":\"main\",\"usageScope\":\"turn\",\"usage\":{\"inputOther\":100,\"inputCacheRead\":800,\"inputCacheCreation\":30,\"output\":20}}\n", at.UnixMilli())
	}
	write(wire, usage(now.Add(-6*time.Minute))+usage(now.Add(-time.Minute))+
		fmt.Sprintf("{\"type\":\"context.append_loop_event\",\"time\":%d,\"event\":{\"type\":\"step.end\",\"usage\":{\"inputOther\":100,\"output\":20}}}\n", now.UnixMilli()))
	rows, err := NewSessionRepository(home).RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if row := rows[0]; row.Session.Title != "Current work" || row.TokensPerHour == nil || *row.TokensPerHour != 1800 {
		t.Fatalf("row=%+v", row)
	}

	idle := now.Add(-10 * time.Minute)
	if err := os.Chtimes(wire, idle, idle); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "agents", "agent-1", "wire.jsonl")
	if err := os.MkdirAll(filepath.Dir(child), 0700); err != nil {
		t.Fatal(err)
	}
	write(child, fmt.Sprintf("{\"type\":\"usage.record\",\"time\":%d,\"agentId\":\"agent-1\",\"usageScope\":\"turn\",\"usage\":{\"output\":10}}\n", now.UnixMilli()))
	rows, err = NewSessionRepository(home).RecentSessionUsage(t.Context(), now.Add(-5*time.Minute), now)
	if err != nil || len(rows) != 1 || rows[0].Session.ParentRef.ID != "s" || rows[0].ParentTitle != "Current work" {
		t.Fatalf("active subagent lost its idle parent's metadata: rows=%+v err=%v", rows, err)
	}
}
