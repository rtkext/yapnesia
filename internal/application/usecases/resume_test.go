package usecases

import (
	"testing"

	"yapnesia/internal/domain/entity"
)

func TestResumeShellQuotesDirectoryAndEveryArgument(t *testing.T) {
	command := entity.ResumeCommand{
		Dir:        "/work/O'Reilly repo",
		Executable: "test-agent",
		Args:       []string{"resume", "literal;$(pwd)", "O'Reilly", ""},
		Env:        []string{"AGENT_HOME=/work/agent config"},
	}
	want := `cd -P '/work/O'"'"'Reilly repo' && env 'AGENT_HOME=/work/agent config' test-agent resume 'literal;$(pwd)' 'O'"'"'Reilly' ''`
	if got := ResumeShell(command); got != want {
		t.Fatalf("shell command = %q; want %q", got, want)
	}
}
