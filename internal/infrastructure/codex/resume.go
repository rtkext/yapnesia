package codex

import (
	"fmt"
	"os"
	"path/filepath"

	"yapnesia/internal/domain/entity"

	"github.com/google/uuid"
)

func (r *SessionRepository) ResumeCommand(id string) (entity.ResumeCommand, error) {
	if uuid.Validate(id) != nil {
		return entity.ResumeCommand{}, fmt.Errorf("Codex resume requires a session UUID")
	}
	command := entity.ResumeCommand{Executable: r.binary, Args: []string{"resume", id}}
	// Configured repositories pin the startup path; direct callers keep their environment fallback.
	if r.pinHome || os.Getenv("CODEX_HOME") != "" {
		home, err := filepath.Abs(r.home)
		if err != nil {
			return entity.ResumeCommand{}, err
		}
		command.Env = []string{"CODEX_HOME=" + home}
	}
	return command, nil
}
