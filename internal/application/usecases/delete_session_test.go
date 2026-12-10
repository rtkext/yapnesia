package usecases

import (
	"context"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type blockedDeleter struct{ t *testing.T }

func (blockedDeleter) Source() entity.SessionSource { return entity.SessionSourceCodex }
func (d blockedDeleter) DeleteSession(_ context.Context, id string) error {
	d.t.Fatalf("invalid deletion reached the provider: %q", id)
	return nil
}

func TestDeleteRejectsUnsupportedSubagentAndOptionAsID(t *testing.T) {
	for name, session := range map[string]entity.SessionMetadata{
		"unsupported":                     {Ref: entity.SessionRef{Source: entity.SessionSourceAntigravity, ID: "main"}},
		"subagent without a known parent": {Ref: entity.SessionRef{Source: entity.SessionSourceCodex, ID: "worker"}, IsSubagent: true},
		"option instead of an ID":         {Ref: entity.SessionRef{Source: entity.SessionSourceCodex, ID: "--all"}},
	} {
		t.Run(name, func(t *testing.T) {
			uc, err := NewDeleteSessionUseCase([]ports.SessionDeleter{blockedDeleter{t}})
			if err != nil {
				t.Fatal(err)
			}
			if err := uc.Execute(t.Context(), session); err == nil {
				t.Fatal("wanted a refusal")
			}
		})
	}
}
