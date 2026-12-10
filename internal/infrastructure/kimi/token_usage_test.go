package kimi

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

func TestReadTokenUsageCountsTurnScopeWithKnownCacheAccounting(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "workspace", "s")
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	usage := func(hours int, agent, scope, model, values string) string {
		return fmt.Sprintf(`{"type":"usage.record","time":%d,"agentId":%q,"usageScope":%q,"model":%q,"usage":%s}`+"\n",
			now.Add(time.Duration(hours)*time.Hour).UnixMilli(), agent, scope, model, values)
	}
	write(filepath.Join(home, "session_index.jsonl"), fmt.Sprintf(`{"sessionId":"s","sessionDir":%q,"workDir":"/work/services"}`+"\n", dir))
	known := `{"inputOther":100,"inputCacheRead":800,"inputCacheCreation":30,"output":20}`
	write(filepath.Join(dir, "agents", "main", "wire.jsonl"),
		usage(-48, "main", "turn", "kimi", known)+usage(-1, "main", "turn", "kimi", known)+
			usage(0, "main", "session", "kimi", known)+usage(0, "agent-1", "turn", "kimi", known))
	write(filepath.Join(dir, "agents", "agent-1", "wire.jsonl"),
		usage(0, "agent-1", "turn", "child-model", `{"inputOther":20,"output":5}`))

	got, err := NewSessionRepository(home).ReadTokenUsage(t.Context(), now.Add(-24*time.Hour), now)
	want := entity.TokenUsageTotals{
		{Agent: entity.SessionSourceKimi, Model: "kimi", Project: "/work/services"}:        {Total: 950, CacheableInput: 930, CachedInput: 800},
		{Agent: entity.SessionSourceKimi, Model: "child-model", Project: "/work/services"}: {Total: 25},
	}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("usage = %+v, %v; want %+v", got, err, want)
	}
}
