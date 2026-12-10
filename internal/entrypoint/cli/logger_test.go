package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type fixedLogClock struct {
	zapcore.Clock
	now time.Time
}

func (c fixedLogClock) Now() time.Time { return c.now }

func TestAppLoggerUsesConfiguredLevelEncodingAndDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yapnesia.log")
	t.Setenv("LOG_LEVEL", "warning")
	t.Setenv("LOG_ENCODING", "json")
	t.Setenv("LOG_TIME_ENCODING", "RFC3339Nano")
	t.Setenv("LOG_OUTPUT_PATH", path)
	var logger *zap.Logger
	app := NewApp(fx.Populate(&logger))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 12, 10, 12, 0, 0, 123456789, time.UTC)
	logger = logger.WithOptions(zap.WithClock(fixedLogClock{Clock: zapcore.DefaultClock, now: stamp}))
	logger.Info("hidden detail")
	logger.Warn("visible warning")
	if err := logger.Sync(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Level, Msg string
		Timestamp  string `json:"ts"`
	}
	if err := json.Unmarshal(raw, &record); err != nil || record.Level != "warn" || record.Msg != "visible warning" {
		t.Fatalf("expected exactly one warning in JSON: %q, err=%v", raw, err)
	}
	if record.Timestamp != stamp.Format(time.RFC3339Nano) {
		t.Fatalf("warning did not use RFC3339Nano: %q", record.Timestamp)
	}
}
