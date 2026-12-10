package antigravity

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"
)

func TestDeleteSessionAntigravityCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executable uses /bin/sh")
	}
	for _, tc := range []struct {
		name, id, action, wantError                         string
		desktop, changeHome, transcriptOnly, invoked, child bool
		linkedToDesktop                                     bool
	}{
		{name: "exact selected conversation", id: cliID, invoked: true},
		{name: "active conversation skipped", id: cliID, action: "skip", invoked: true, wantError: "still exists"},
		{name: "known descendant persists", id: cliID, action: "main-only", invoked: true, child: true, wantError: "still exists"},
		{name: "subagent", id: childID, child: true, wantError: "subagent"},
		{name: "prefix", id: cliID[:20], wantError: "UUID"},
		{name: "Desktop", id: cliID, desktop: true, wantError: "only supported"},
		{name: "profile changed", id: cliID, changeHome: true, wantError: "home"},
		{name: "CLI store points at Desktop", id: cliID, linkedToDesktop: true, wantError: "real directory"},
		{name: "transcript without native DB", id: cliID, transcriptOnly: true, wantError: "database"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for _, name := range []string{"antigravity", "antigravity-cli"} {
				store := filepath.Join(home, ".gemini", name)
				if err := os.MkdirAll(filepath.Join(store, "conversations"), 0700); err != nil {
					t.Fatal(err)
				}
				db := summaryFixture(t, store)
				addSummary(t, db, cliID, "Target", "", "[]", "", 0)
				transcriptPath := writeTranscript(t, store, cliID, "transcript.jsonl", inputLine("Selected"))
				artifactPath := filepath.Join(store, "brain", cliID, "implementation_plan.md")
				if err := os.WriteFile(artifactPath, []byte("fixture plan"), 0600); err != nil {
					t.Fatal(err)
				}
				if !tc.transcriptOnly || name == "antigravity" {
					writeAntigravityDatabase(t, store, cliID)
				}
				if tc.child && name == "antigravity-cli" {
					addSummary(t, db, childID, "Subagent", "", "[]", cliID, 1)
					writeAntigravityDatabase(t, store, childID)
				}
				t.Cleanup(func() {
					for _, path := range []string{transcriptPath, artifactPath} {
						if _, err := os.Stat(path); err != nil {
							t.Errorf("preserved artifact %q: %v", path, err)
						}
					}
				})
			}
			cliStore := filepath.Join(home, ".gemini", "antigravity-cli")
			desktopStore := filepath.Join(home, ".gemini", "antigravity")
			if tc.linkedToDesktop {
				// Leave the CLI fixture and artifact checks on their original files.
				linkHome := t.TempDir()
				if err := os.Mkdir(filepath.Join(linkHome, ".gemini"), 0700); err != nil {
					t.Fatal(err)
				}
				cliStore = filepath.Join(linkHome, ".gemini", "antigravity-cli")
				if err := os.Symlink(desktopStore, cliStore); err != nil {
					t.Fatal(err)
				}
				home = linkHome
			}
			dir := t.TempDir()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			invoked := filepath.Join(dir, "invoked")
			script := `#!/bin/sh
printf '%s\n' "$@" > "$YAPNESIA_TEST_INVOKED"
exec "$YAPNESIA_TEST_EXE" -test.run '^TestAntigravityCleanExecutable$' -- "$@"
`
			if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			t.Setenv("YAPNESIA_TEST_EXE", exe)
			t.Setenv("YAPNESIA_TEST_INVOKED", invoked)
			t.Setenv("YAPNESIA_TEST_HOME", home)
			t.Setenv("YAPNESIA_TEST_CLEAN_ACTION", tc.action)
			currentHome := home
			if tc.changeHome {
				currentHome = t.TempDir()
			}
			t.Setenv("HOME", currentHome)
			r := NewRepository(entity.SessionSourceAntigravityCLI, cliStore, "")
			if tc.desktop {
				r = NewRepository(entity.SessionSourceAntigravity, desktopStore, cliStore)
			}
			err = r.DeleteSession(t.Context(), tc.id)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("DeleteSession() = %v, want %q", err, tc.wantError)
			}
			b, err := os.ReadFile(invoked)
			if tc.invoked {
				if err != nil || !slices.Equal(strings.Fields(string(b)), []string{"conversations", "clean", "--yes", tc.id}) {
					t.Fatalf("native arguments = %q, %v", b, err)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected native invocation: %q, %v", b, err)
			}
			if _, err := os.Stat(filepath.Join(desktopStore, "conversations", cliID+".db")); err != nil {
				t.Fatalf("Desktop mirror changed: %v", err)
			}
		})
	}
}

func writeAntigravityDatabase(t *testing.T, store, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(store, "conversations", id+".db"), []byte("native fixture DB"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityCleanExecutable(t *testing.T) {
	home := os.Getenv("YAPNESIA_TEST_HOME")
	if len(os.Args) < 6 || home == "" {
		return
	}
	if os.Getenv("HOME") != home {
		t.Fatalf("native operation used home %q instead of %q", os.Getenv("HOME"), home)
	}
	action := os.Getenv("YAPNESIA_TEST_CLEAN_ACTION")
	if action == "skip" {
		return
	}
	store := filepath.Join(home, ".gemini", "antigravity-cli")
	db, err := sql.Open("sqlite", filepath.Join(store, catalogFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id := os.Args[len(os.Args)-1]
	if _, err := db.Exec("DELETE FROM conversation_summaries WHERE conversation_id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store, "conversations", id+".db")); err != nil {
		t.Fatal(err)
	}
}
