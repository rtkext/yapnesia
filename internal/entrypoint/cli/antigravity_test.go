package cli

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestAntigravityResumeUsesNativeCLIOnlyForCLIConversations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var resume usecases.ResumeUseCase
	if err := NewApp(fx.NopLogger, fx.Populate(&resume)).Err(); err != nil {
		t.Fatal(err)
	}

	const id = "a1b2c3d4-e5f6-4789-abcd-ef1234567890"
	session := entity.SessionMetadata{
		Ref: entity.SessionRef{Source: "antigravity-cli", ID: id},
		CWD: t.TempDir(),
	}
	cmd, err := resume.Execute(session)
	if err != nil || filepath.Base(cmd.Executable) != "agy" || cmd.Dir != session.CWD || !slices.Equal(cmd.Args, []string{"--conversation", id}) || len(cmd.Env) != 0 {
		t.Fatalf("expected native Antigravity CLI resume, got %+v: %v", cmd, err)
	}
	session.Ref.ID = "not-a-uuid"
	if _, err := resume.Execute(session); err == nil {
		t.Error("Antigravity CLI must reject malformed IDs")
	}
	session.Ref.Source, session.Ref.ID = "antigravity", id
	if _, err := resume.Execute(session); err == nil {
		t.Error("Antigravity Desktop must not launch the CLI to resume")
	}
}

func TestDesktopPromptActivatesTheSharedAntigravityBadge(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGY_ADC_AUTH", "")
	t.Setenv("GOOGLE_CLOUD_QUOTA_PROJECT", "")
	desktop := filepath.Join(home, ".gemini", "antigravity")
	if err := os.MkdirAll(desktop, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(desktop, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE conversation_summaries (
		last_user_input_time DATETIME, last_user_input_step_index INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO conversation_summaries VALUES (?, 0)", time.Now().Add(-time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	var activity usecases.SessionActivityUseCase
	if err := NewApp(fx.NopLogger, fx.Populate(&activity)).Err(); err != nil {
		t.Fatal(err)
	}
	if !activity.Active(t.Context(), entity.SessionSourceAntigravity) {
		t.Fatal("a recent Desktop prompt must activate the shared badge without a CLI catalog")
	}
	if activity.Active(t.Context(), entity.SessionSourceAntigravityCLI) {
		t.Fatal("CLI must not register an independent quota activity source")
	}
}
