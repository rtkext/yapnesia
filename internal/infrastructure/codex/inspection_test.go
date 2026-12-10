package codex

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"yapnesia/internal/application/ports"
)

func TestInspectSessionMovedAfterCatalog(t *testing.T) {
	for _, destination := range []string{"archived_sessions", "not_indexed"} {
		t.Run(destination, func(t *testing.T) {
			home := t.TempDir()
			for _, dir := range []string{"sessions", destination} {
				if err := os.Mkdir(filepath.Join(home, dir), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			path := "sessions/rollout-active.jsonl"
			if err := os.WriteFile(filepath.Join(home, path), []byte(`{"type":"session_meta","payload":{"id":"moved","cwd":"/work"}}`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(home)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			files, err := catalog(t.Context(), root, nil)
			if err != nil || files["moved"].path != path {
				t.Fatalf("catalog: %+v, %v", files, err)
			}
			if err := root.Rename(path, destination+"/rollout-active.jsonl"); err != nil {
				t.Fatal(err)
			}
			got, err := inspect(t.Context(), root, files["moved"].path, "moved")
			if destination == "archived_sessions" {
				if err != nil || got.Metadata.Ref.ID != "moved" {
					t.Fatalf("inspecting archived session: %+v, %v", got, err)
				}
			} else if !errors.Is(err, ports.ErrSessionNotFound) {
				t.Fatalf("inspecting removed session: %v", err)
			}
		})
	}
}
