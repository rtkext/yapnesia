package antigravity

import (
	"errors"

	"yapnesia/internal/domain/entity"
)

func (r *Repository) ResumeCommand(id string) (entity.ResumeCommand, error) {
	if r.source != entity.SessionSourceAntigravityCLI {
		return entity.ResumeCommand{}, errors.New("resume is only supported for Antigravity CLI")
	}
	if r.customHistory {
		return entity.ResumeCommand{}, errors.New("Antigravity CLI cannot resume from a custom history path")
	}
	if !validSessionID(id) {
		return entity.ResumeCommand{}, errors.New("Antigravity CLI resume requires a session UUID")
	}
	return entity.ResumeCommand{Executable: r.binary, Args: []string{"--conversation", id}}, nil
}
