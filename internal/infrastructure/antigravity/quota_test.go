package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"

	"go.uber.org/fx"
)

func TestQuotaReadsNativeUsageGroups(t *testing.T) {
	binary := quotaExecutable(t, `/bin/cat <<'EOF'
{
  "status":"SUCCESS",
  "usage":{"input_tokens":74,"output_tokens":20},
  "command":{"name":"usage","data":{"groups":[
    {"name":"Fixture One","description":"","buckets":[
      {"id":"one_week","name":"Week","window":"weekly","remaining_fraction":0.625,"reset_time":"2030-01-02T03:04:05Z"},
      {"id":"one_short","name":"Short","window":"5h","remaining_fraction":0,"reset_time":"bad"}
    ]},
    {"name":"Fixture Two","description":"","buckets":[
      {"id":"two_week","name":"Week","window":"weekly","remaining_fraction":1},
      {"id":"two_short","name":"Short","window":"5h","reset_time":"2030-01-02T04:05:06.123Z"},
      {"id":"two_bad","name":"Bad","window":"weekly","remaining_fraction":1.25},
      {"id":"two_missing","name":"Missing","window":"5h"},
      {"id":"two_unknown","name":"Unknown","window":"custom","remaining_fraction":0.5}
    ]}
  ]}}
}
EOF`)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", filepath.Dir(binary))
	startup := entity.ProviderStartupSettings{Paths: entity.ProviderSettings{
		entity.SessionSourceAntigravityCLI: {Binary: binary},
	}}
	type quotaProviders struct {
		fx.In
		Providers []ports.QuotaProvider `group:"quota_providers"`
	}
	var quotas quotaProviders
	app := fx.New(fx.NopLogger, Module, fx.Supply(providerconfig.NewRuntime(startup)), fx.Populate(&quotas))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	if len(quotas.Providers) != 1 || quotas.Providers[0].Source != entity.SessionSourceAntigravity {
		t.Fatalf("expected one shared Antigravity quota, got %+v", quotas.Providers)
	}
	before := time.Now()
	snapshot, err := quotas.Providers[0].Reader.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Source != entity.QuotaCLI || snapshot.ObservedAt.Before(before) || snapshot.ObservedAt.After(time.Now()) ||
		snapshot.FiveHour != nil || snapshot.Weekly != nil || snapshot.Monthly != nil {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	if len(snapshot.Groups) != 2 || snapshot.Groups[0].Name != "Fixture One" || snapshot.Groups[1].Name != "Fixture Two" {
		t.Fatalf("unexpected groups: %+v", snapshot.Groups)
	}
	for i, want := range [][]struct {
		label, reset string
		duration     time.Duration
		percent      float64 // Negative means unknown.
	}{
		{{"7d", "2030-01-02T03:04:05Z", 7 * 24 * time.Hour, 62.5}, {"5h", "", 5 * time.Hour, 0}},
		{{"7d", "", 7 * 24 * time.Hour, 100}, {"5h", "2030-01-02T04:05:06.123Z", 5 * time.Hour, -1}},
	} {
		got := snapshot.Groups[i].Buckets
		if len(got) != len(want) {
			t.Fatalf("group %d: got %d windows, want %d", i, len(got), len(want))
		}
		for j, w := range want {
			bucket := got[j]
			if bucket.Label != w.label || bucket.Window == nil || bucket.Window.Duration != w.duration {
				t.Fatalf("group %d window %d: got %+v, want %q (%v)", i, j, bucket, w.label, w.duration)
			}
			reset, _ := time.Parse(time.RFC3339, w.reset)
			remaining := bucket.Window.RemainingPercent
			if !bucket.Window.ResetsAt.Equal(reset) ||
				w.percent < 0 && remaining != nil || w.percent >= 0 && (remaining == nil || *remaining != w.percent) {
				t.Fatalf("group %d window %d: got %+v, want reset %q and percent %v", i, j, bucket.Window, w.reset, w.percent)
			}
		}
	}
}

func TestQuotaRejectsFailedOrUnusableNativeUsage(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"exit failure", `printf 'PRIVATE-FIXTURE-OUTPUT\n'; printf 'PRIVATE-FIXTURE-OUTPUT\n' >&2; exit 1`},
		{"reported failure", `printf '%s\n' '{"status":"FAILURE","command":{"name":"usage","data":{}},"message":"PRIVATE-FIXTURE-OUTPUT"}'`},
		{"wrong command", `printf '%s\n' '{"status":"SUCCESS","command":{"name":"version","data":{"groups":[{"name":"Fixture","buckets":[{"window":"5h","remaining_fraction":0}]}]}}}'`},
		{"token usage only", `printf '%s\n' '{"status":"SUCCESS","usage":{"input_tokens":0},"command":{"name":"usage","data":{}}}'`},
		{"oversized stdout", `printf '%*s' 1048577 ''; printf '%s\n' '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Fixture","buckets":[{"window":"5h","remaining_fraction":0}]}]}}}'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := (quotaRepository{binary: quotaExecutable(t, tc.script)}).Read(t.Context())
			if err == nil || strings.Contains(err.Error(), "PRIVATE-FIXTURE-OUTPUT") || snapshot.Available() {
				t.Fatalf("Read() = %+v, %v; want a redacted error and no available quota", snapshot, err)
			}
		})
	}
}

func TestQuotaReadHonorsCancellation(t *testing.T) {
	binary := quotaExecutable(t, `exec /bin/sleep 20`)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := (quotaRepository{binary: binary}).Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read() = %v, want deadline exceeded", err)
	}
}

func quotaExecutable(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake executable uses /bin/sh")
	}
	binary := filepath.Join(t.TempDir(), "agy fixture")
	script := "#!/bin/sh\n" + `[ "$#" = 2 ] && [ "$1" = "usage" ] && [ "$2" = "--json" ] || exit 64` + "\n" + body + "\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return binary
}
