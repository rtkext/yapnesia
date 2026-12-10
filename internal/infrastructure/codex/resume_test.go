package codex

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/providerconfig"
)

const resumeID = "01841f2e-7ea5-7cff-a126-d75f8c99bbfb"

func TestConfiguredResumeKeepsStartupStoreAfterDirectoryChange(t *testing.T) {
	startupHome, project := t.TempDir(), t.TempDir()
	t.Chdir(startupHome)
	t.Setenv("HOME", startupHome)
	t.Setenv("CODEX_HOME", "")
	home := filepath.Join(startupHome, ".codex")
	dir := filepath.Join(home, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", resumeID, project) +
		`{"type":"event_msg","payload":{"type":"user_message","message":"Review the patch"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout-fixture.jsonl"), []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newConfiguredSessionRepository(providerconfig.NewRuntime(entity.ProviderStartupSettings{}))
	rows, err := r.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatalf("startup catalog = %+v, %v", rows, err)
	}

	t.Chdir(project)
	t.Setenv("HOME", project)
	command, err := usecases.NewResumeUseCase([]ports.Cmd{r}).Execute(rows[0])
	if err != nil || command.Dir != project ||
		!slices.Equal(command.Args, []string{"resume", resumeID}) ||
		!slices.Equal(command.Env, []string{"CODEX_HOME=" + home}) {
		t.Fatalf("resume = %+v, %v; want project %q and store %q", command, err, project, home)
	}
}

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
