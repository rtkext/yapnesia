package cli

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestResumeWiresCommandsForCurrentProviders(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, key := range []string{"CODEX_HOME", "KIMI_CODE_HOME", "OPENCODE_DB", "XDG_DATA_HOME"} {
		t.Setenv(key, "")
	}
	seedOpenCodeResumeDB(t, filepath.Join(os.Getenv("HOME"), ".local", "share", "opencode", "opencode.db"))
	var resume usecases.ResumeUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&resume))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source entity.SessionSource
		id     string
		want   []string
	}{
		{entity.SessionSourceCodex, "01841f2e-7ea5-7cff-a126-d75f8c99bbfb", []string{"codex", "resume", "01841f2e-7ea5-7cff-a126-d75f8c99bbfb"}},
		{entity.SessionSourceKimi, "kimi-id", []string{"kimi", "--session", "kimi-id"}},
		{entity.SessionSourceOpenCode, "ses_123", []string{"opencode", "--session", "ses_123", "--standalone"}},
	} {
		t.Run(string(tc.source), func(t *testing.T) {
			session := entity.SessionMetadata{Ref: entity.SessionRef{Source: tc.source, ID: tc.id}, CWD: "/work/repo"}
			cmd, err := resume.Execute(session)
			if err != nil || cmd.Dir != "/work/repo" || !slices.Equal(append([]string{filepath.Base(cmd.Executable)}, cmd.Args...), tc.want) {
				t.Fatalf("resume = %+v, %v; want %q in /work/repo", cmd, err, tc.want)
			}
			if tc.source == entity.SessionSourceOpenCode {
				want := "OPENCODE_DB=" + filepath.Join(os.Getenv("HOME"), ".local", "share", "opencode", "opencode.db")
				if !slices.Contains(cmd.Env, want) {
					t.Fatalf("default V2 resume did not pin the indexed DB: %+v", cmd)
				}
			}
			session.IsSubagent = true
			if cmd, err := resume.Execute(session); cmd.Executable != "" || err == nil || !strings.Contains(err.Error(), "main sessions") {
				t.Fatalf("subagent should not have a resume command: %+v, %v", cmd, err)
			}
		})
	}

	for _, tc := range []struct {
		source        entity.SessionSource
		id, dir, want string
	}{
		{entity.SessionSourceKimi, "kimi-id/agent-1", "/work/repo", "subagent"},
		{entity.SessionSourceCodex, "--last", "/work/repo", "session ID"},
		{entity.SessionSourceCodex, "a-different-session-title", "/work/repo", "session UUID"},
		{entity.SessionSourceCodex, "id", "relative/path", "project directory"},
		{entity.SessionSource("unknown"), "id", "/work/repo", "not supported"},
	} {
		_, err := resume.Execute(entity.SessionMetadata{Ref: entity.SessionRef{Source: tc.source, ID: tc.id}, CWD: tc.dir})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("resume %v/%q = %v; want error about %s", tc.source, tc.id, err, tc.want)
		}
	}
}

func TestResumePreservesTheCatalogStorageWithRelativeOverrides(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", "codex home")
	t.Setenv("KIMI_CODE_HOME", "kimi home")
	t.Setenv("XDG_DATA_HOME", "agent data")
	t.Setenv("OPENCODE_DB", "custom.db")
	seedOpenCodeResumeDB(t, filepath.Join(cwd, "agent data", "opencode", "custom.db"))
	var resume usecases.ResumeUseCase
	app := NewApp(fx.NopLogger, fx.Populate(&resume))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ref        entity.SessionRef
		key, value string
	}{
		{entity.SessionRef{Source: entity.SessionSourceCodex, ID: "01841f2e-7ea5-7cff-a126-d75f8c99bbfb"}, "CODEX_HOME", "codex home"},
		{entity.SessionRef{Source: entity.SessionSourceKimi, ID: "kimi-id"}, "KIMI_CODE_HOME", "kimi home"},
		{entity.SessionRef{Source: entity.SessionSourceOpenCode, ID: "ses_123"}, "OPENCODE_DB", "agent data/opencode/custom.db"},
	} {
		command, err := resume.Execute(entity.SessionMetadata{Ref: tc.ref, CWD: cwd})
		want := []string{tc.key + "=" + filepath.Join(cwd, tc.value)}
		if err != nil || !slices.Equal(command.Env, want) ||
			(tc.ref.Source == entity.SessionSourceOpenCode && !slices.Contains(command.Args, "--standalone")) {
			t.Errorf("%s resume should use the catalog's storage after chdir: %+v, %v; want %q", tc.ref.Source, command, err, want)
		}
	}
}

func seedOpenCodeResumeDB(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE session_v2(id TEXT PRIMARY KEY);
		CREATE TABLE session_message(id TEXT PRIMARY KEY);
		INSERT INTO session_v2 VALUES ('ses_123');`); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareResumeRequiresDirectoryAndExecutable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	command := entity.ResumeCommand{Dir: filepath.Join(dir, "missing"), Executable: "yapnesia-missing-cli"}
	if launch, err := prepareResume(t.Context(), command); launch != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing project should prevent handoff: %v", err)
	}
	command.Dir = dir
	if launch, err := prepareResume(t.Context(), command); launch != nil || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing executable should prevent handoff: %v", err)
	}
	command.Executable = filepath.Join(dir, "yapnesia-missing-cli")
	if launch, err := prepareResume(t.Context(), command); launch != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing executable at an explicit path should prevent handoff: %v", err)
	}
}

func TestPrepareResumeRejectsDirectoryWithoutSearchAccess(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if _, err := os.Stat(dir + string(os.PathSeparator) + "."); !errors.Is(err, fs.ErrPermission) {
		t.Skip("permission bits do not deny directory traversal for this test user")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launch, err := prepareResume(t.Context(), entity.ResumeCommand{Dir: dir, Executable: executable})
	if launch != nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("inaccessible directory should prevent handoff: %v", err)
	}
}
