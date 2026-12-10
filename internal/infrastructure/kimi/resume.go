package kimi

import (
	"errors"
	"os"
	"strings"

	"yapnesia/internal/domain/entity"
)

func (r *SessionRepository) ResumeCommand(id string) (entity.ResumeCommand, error) {
	if strings.Contains(id, "/") {
		return entity.ResumeCommand{}, errors.New("Kimi Code cannot resume a subagent directly")
	}
	command := entity.ResumeCommand{Executable: r.binary, Args: []string{"--session", id}}
	if r.pinHome || os.Getenv("KIMI_CODE_HOME") != "" {
		command.Env = []string{"KIMI_CODE_HOME=" + r.home}
	}
	return command, nil
}
