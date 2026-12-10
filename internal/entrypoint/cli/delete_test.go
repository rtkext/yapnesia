package cli

import (
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestDeleteCapabilitiesReachTheUseCaseWithoutEnablingDesktop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var deletion usecases.DeleteSessionUseCase
	if err := NewApp(fx.NopLogger, fx.Populate(&deletion)).Err(); err != nil {
		t.Fatal(err)
	}
	for source, available := range map[entity.SessionSource]bool{
		entity.SessionSourceCodex:          true,
		entity.SessionSourceOpenCode:       true,
		entity.SessionSourceAntigravityCLI: true,
		entity.SessionSourceAntigravity:    false,
		entity.SessionSourceKimi:           false,
	} {
		err := deletion.Check(entity.SessionMetadata{Ref: entity.SessionRef{Source: source, ID: "main"}})
		if (err == nil) != available {
			t.Errorf("%s delete capability available = %t, want %t (error: %v)", source, err == nil, available, err)
		}
	}
}
