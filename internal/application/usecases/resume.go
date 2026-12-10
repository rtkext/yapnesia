package usecases

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type ResumeUseCase struct {
	providers []ports.Cmd
}

func NewResumeUseCase(providers []ports.Cmd) ResumeUseCase {
	return ResumeUseCase{providers: providers}
}

func (u ResumeUseCase) Execute(session entity.SessionMetadata) (entity.ResumeCommand, error) {
	if session.IsSubagent {
		return entity.ResumeCommand{}, fmt.Errorf("resume is only available for main sessions")
	}
	ref, cwd := session.Ref, session.CWD
	if ref.ID == "" || strings.HasPrefix(ref.ID, "-") || strings.ContainsFunc(ref.ID, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return entity.ResumeCommand{}, fmt.Errorf("invalid session ID")
	}
	if !filepath.IsAbs(cwd) || strings.ContainsFunc(cwd, unicode.IsControl) {
		return entity.ResumeCommand{}, fmt.Errorf("session has no valid project directory")
	}
	for _, provider := range u.providers {
		if provider.Source() == ref.Source {
			command, err := provider.ResumeCommand(ref.ID)
			if err != nil {
				return entity.ResumeCommand{}, err
			}
			command.Dir = cwd
			return command, nil
		}
	}
	return entity.ResumeCommand{}, fmt.Errorf("resume is not supported for %q", ref.Source)
}

// ResumeShell formats a command for copying only; launching it does not use a shell.
func ResumeShell(command entity.ResumeCommand) string {
	parts := []string{"cd", "-P", shellWord(command.Dir), "&&"}
	if len(command.Env) > 0 {
		parts = append(parts, "env")
		for _, assignment := range command.Env {
			parts = append(parts, shellWord(assignment))
		}
	}
	parts = append(parts, shellWord(command.Executable))
	for _, arg := range command.Args {
		parts = append(parts, shellWord(arg))
	}
	return strings.Join(parts, " ")
}

func shellWord(word string) string {
	if word != "" && !strings.ContainsFunc(word, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./-:", r))
	}) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'"'"'`) + "'"
}
