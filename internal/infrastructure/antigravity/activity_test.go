package antigravity

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func promptCatalog(t *testing.T, home string) *sql.DB {
	t.Helper()
	db := summaryFixture(t, home)
	for _, statement := range []string{
		`ALTER TABLE conversation_summaries ADD COLUMN last_user_input_time DATETIME`,
		`ALTER TABLE conversation_summaries ADD COLUMN last_user_input_step_index INTEGER NOT NULL DEFAULT -1`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestQuotaActivityReadsOnlyNativeUserInput(t *testing.T) {
	home, desktop := t.TempDir(), t.TempDir()
	db := promptCatalog(t, home)
	now := time.Now().UTC()
	want := now.Add(-2 * time.Minute)
	const nativeTime = "2006-01-02 15:04:05.999999999-07:00"
	if _, err := db.Exec(`INSERT INTO conversation_summaries
		(conversation_id, last_modified_time, last_user_input_time, last_user_input_step_index) VALUES
		  ('00000000-0000-4000-8000-000000000001',?, ?,0),
		  ('00000000-0000-4000-8000-000000000002',?, ?,-1),
		  ('00000000-0000-4000-8000-000000000003',?, 'not a timestamp',4),
		  ('00000000-0000-4000-8000-000000000004',?, ?,2),
		  ('00000000-0000-4000-8000-000000000005',?, ?,3)`,
		now.Format(nativeTime), want.Format(nativeTime),
		now.Format(nativeTime), now.Add(-time.Minute).Format(nativeTime),
		now.Format(nativeTime),
		now.Format(nativeTime), want.Add(-time.Minute).In(time.FixedZone("UTC+1", 3600)).Format(nativeTime),
		now.Format(nativeTime), now.Add(time.Hour).Format(nativeTime)); err != nil {
		t.Fatal(err)
	}

	r := quotaActivity{cliHome: home, desktopHome: desktop}
	if got := r.LastPromptAt(t.Context()); !got.Equal(want) {
		t.Fatalf("LastPromptAt = %v, want %v", got, want)
	}
	// Older or unavailable catalogs must not cause a fallback to summary updates.
	older := summaryFixture(t, desktop)
	addSummary(t, older, cliID, "Updated", "", "[]", "", 0)
	if got := (quotaActivity{cliHome: desktop}).LastPromptAt(t.Context()); !got.IsZero() {
		t.Fatalf("old catalog inferred prompt activity: %v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := r.LastPromptAt(ctx); !got.IsZero() {
		t.Fatalf("canceled read reported prompt activity: %v", got)
	}
}

func TestQuotaActivityUsesNewestPromptFromEitherCatalog(t *testing.T) {
	desktop, cli := t.TempDir(), t.TempDir()
	insert := func(home string, at time.Time) {
		db := promptCatalog(t, home)
		if _, err := db.Exec(`INSERT INTO conversation_summaries
			(conversation_id, last_user_input_time, last_user_input_step_index) VALUES (?, ?, 0)`,
			// A mirrored ID in both catalogs must not cause the fresher observation to be ignored.
			cliID, at.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	recent, earlier := now.Add(-time.Minute), now.Add(-time.Hour)
	insert(desktop, recent)
	insert(cli, earlier)
	for _, tc := range []struct {
		reader quotaActivity
		want   time.Time
	}{
		{quotaActivity{cliHome: cli, desktopHome: desktop}, recent},
		{quotaActivity{cliHome: filepath.Join(cli, "missing"), desktopHome: desktop}, recent},
		{quotaActivity{cliHome: desktop, desktopHome: cli}, recent},
		{quotaActivity{cliHome: cli}, earlier},
	} {
		if got := tc.reader.LastPromptAt(t.Context()); !got.Equal(tc.want) {
			t.Fatalf("LastPromptAt = %v, want %v", got, tc.want)
		}
	}
}

func TestExplicitAuthenticationOverridesKeepQuotaActivityCLIOnly(t *testing.T) {
	for _, tc := range []struct {
		name, path, config, adc, project string
		wantShared                       bool
	}{
		{name: "default shared sign-in", wantShared: true},
		{name: "CLI API key settings", path: "antigravity-cli/settings.json", config: `{"modelProvider":"gemini"}`},
		{name: "Desktop ADC settings", path: "config/config.json", config: `{"userSettings":{"enableAdc":true}}`},
		{name: "CLI ADC environment", adc: "true"},
		{name: "explicit quota project", project: "other-project"},
		{name: "malformed settings", path: "antigravity-cli/settings.json", config: "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("AGY_ADC_AUTH", tc.adc)
			t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", tc.project)
			if tc.path != "" {
				path := filepath.Join(home, ".gemini", tc.path)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := sharedQuotaSignIn(home); got != tc.wantShared {
				t.Fatalf("sharedQuotaSignIn = %v, want %v", got, tc.wantShared)
			}
		})
	}
}
