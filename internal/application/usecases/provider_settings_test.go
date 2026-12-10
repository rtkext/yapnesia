package usecases_test

import (
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/settings"
)

func TestProviderSettingsSaveValidatesManualPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := settings.Repository{}
	u := usecases.NewProviderSettingsUseCase(repo, nil, entity.ProviderStartupSettings{})
	ctx := t.Context()
	start := entity.ProviderPaths{Binary: "/manual/bin/codex", SessionsPath: "~/.codex alt"}
	got, err := u.Save(ctx, entity.SessionSourceCodex, entity.ProviderPaths{
		Binary: " /manual/bin/codex ", SessionsPath: " ~/.codex alt ",
	})
	if err != nil || got != start {
		t.Fatalf("save of paths not yet on disk = %+v, %v; want %+v", got, err, start)
	}
	for _, tc := range []struct {
		name   string
		source entity.SessionSource
		paths  entity.ProviderPaths
	}{
		{"unknown source", "other", start},
		{"desktop binary", entity.SessionSourceAntigravity, start},
		{"binary name", entity.SessionSourceCodex, entity.ProviderPaths{Binary: "codex"}},
		{"relative history", entity.SessionSourceCodex, entity.ProviderPaths{SessionsPath: "sessions"}},
		{"other user's home", entity.SessionSourceCodex, entity.ProviderPaths{SessionsPath: "~other/.codex"}},
		{"new line", entity.SessionSourceCodex, entity.ProviderPaths{Binary: "/bin/codex\n"}},
		{"terminal control character", entity.SessionSourceCodex, entity.ProviderPaths{SessionsPath: "/tmp/\x1b[31m"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := u.Save(ctx, tc.source, tc.paths); err == nil {
				t.Fatal("invalid provider settings were accepted")
			}
			saved, err := u.Load(ctx)
			if err != nil || len(saved) != 1 || saved[entity.SessionSourceCodex] != start {
				t.Fatalf("invalid save changed config: %+v, %v", saved, err)
			}
		})
	}
}

func TestProviderSettingsDoesNotChangeTheStartupSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	repo := settings.Repository{}
	source := entity.SessionSourceCodex
	before := entity.ProviderPaths{SessionsPath: "/startup"}
	startup := entity.ProviderSettings{source: before}
	u := usecases.NewProviderSettingsUseCase(repo, nil, entity.ProviderStartupSettings{Paths: startup})

	startup[source] = entity.ProviderPaths{SessionsPath: "/mutated"}
	provided := u.Startup()
	provided.Paths[source] = entity.ProviderPaths{SessionsPath: "/also-mutated"}
	if _, err := u.Save(ctx, source, entity.ProviderPaths{SessionsPath: "/next-startup"}); err != nil {
		t.Fatal(err)
	}
	if got := u.Startup(); got.Paths[source] != before {
		t.Fatalf("startup snapshot = %+v; want %+v", got.Paths[source], before)
	}
}
