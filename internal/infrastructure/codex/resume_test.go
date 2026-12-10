package codex

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const resumeID = "01841f2e-7ea5-7cff-a126-d75f8c99bbfb"

func TestDirectResumePinsRelativeRepositoryWhenEnvironmentOverridesHome(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CODEX_HOME", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	r := NewSessionRepository("selected home")
	if command, err := r.ResumeCommand(resumeID); err != nil || len(command.Env) != 0 {
		t.Fatalf("resume without override = %+v, %v", command, err)
	}
	t.Setenv("CODEX_HOME", "another home")
	if command, err := r.ResumeCommand(resumeID); err != nil ||
		!slices.Equal(command.Env, []string{"CODEX_HOME=" + filepath.Join(cwd, "selected home")}) {
		t.Fatalf("resume with override = %+v, %v; want the repository's absolute home", command, err)
	}
}
