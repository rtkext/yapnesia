package ports

import "yapnesia/internal/domain/entity"

// Cmd provides the executable and arguments for resuming a provider's session.
type Cmd interface {
	Source() entity.SessionSource
	ResumeCommand(id string) (entity.ResumeCommand, error)
}
