package codex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"yapnesia/internal/application/ports"
)

const deleteTestID = "019ae12f-3039-7520-8000-31265b4c2460"

func writeDeleteRollout(t *testing.T, home, name, id, source string) {
	t.Helper()
	path := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	header := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"source\":%s}}\n", id, source)
	if err := os.WriteFile(path, []byte(header), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionDeleteRequiresNativeAcknowledgement(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		remove      bool
		copy        bool
		descendant  bool
		wantErr     bool
	}{
		{name: "acknowledged archive", reply: `{"id":3,"result":{}}`, remove: true},
		{name: "acknowledged archive still exists", reply: `{"id":3,"result":{}}`, wantErr: true},
		{name: "manual copy survived", reply: `{"id":3,"result":{}}`, remove: true, copy: true, wantErr: true},
		{name: "spawned grandchild survived removal of parent", reply: `{"id":3,"result":{}}`, remove: true, descendant: true, wantErr: true},
		{name: "native rejection", reply: `{"id":3,"error":{"code":-32601,"message":"Method not found"}}`, remove: true, wantErr: true},
		{name: "wrong request", reply: `{"id":4,"result":{}}`, remove: true, wantErr: true},
		{name: "null result", reply: `{"id":3,"result":null}`, remove: true, wantErr: true},
		{name: "conflicting response", reply: `{"id":3,"result":{},"error":{"code":-32603,"message":"Failed"}}`, remove: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("CODEX_SQLITE_HOME", "")
			resolvedHome, err := filepath.EvalSymlinks(home)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("EXPECTED_CODEX_HOME", resolvedHome)
			target := "archived_sessions/rollout-2026-12-03T09-00-00-" + deleteTestID + ".jsonl"
			writeDeleteRollout(t, home, target, deleteTestID, `"cli"`)
			if tc.remove {
				t.Setenv("REMOVE_ROLLOUT", filepath.Join(home, target))
			} else {
				t.Setenv("REMOVE_ROLLOUT", "")
			}
			if tc.copy {
				writeDeleteRollout(t, home, "archived_sessions/rollout-manual-copy.jsonl", deleteTestID, `"cli"`)
			}
			if tc.descendant {
				const childID = "019ae12f-3039-7520-8000-31265b4c2461"
				const grandchildID = "019ae12f-3039-7520-8000-31265b4c2462"
				child := "sessions/rollout-child.jsonl"
				writeDeleteRollout(t, home, child, childID, `{"subagent":{"thread_spawn":{"parent_thread_id":"`+deleteTestID+`"}}}`)
				writeDeleteRollout(t, home, "archived_sessions/rollout-grandchild.jsonl", grandchildID, `{"subagent":{"thread_spawn":{"parent_thread_id":"`+childID+`"}}}`)
				t.Setenv("REMOVE_CHILD", filepath.Join(home, child))
			} else {
				t.Setenv("REMOVE_CHILD", "")
			}
			fakeCodex(t, `
[ "$1" = app-server ] && [ "$CODEX_HOME" = "$EXPECTED_CODEX_HOME" ] || exit 1
IFS= read -r request || exit 2
case "$request" in *'"method":"initialize"'*) ;; *) exit 3 ;; esac
printf '%s\n' '{"id":1,"result":{}}'
IFS= read -r request || exit 4
case "$request" in *'"method":"initialized"'*) ;; *) exit 5 ;; esac
IFS= read -r request || exit 6
case "$request" in *'"method":"configRequirements/read"'*) ;; *) exit 7 ;; esac
printf '%s\n' '{"id":2,"result":{"requirements":null}}'
IFS= read -r request || exit 7
case "$request" in *'"method":"thread/delete"'*'"threadId":"`+deleteTestID+`"'*) ;; *) exit 7 ;; esac
[ -z "$REMOVE_ROLLOUT" ] || /bin/rm "$REMOVE_ROLLOUT" || exit 8
[ -z "$REMOVE_CHILD" ] || /bin/rm "$REMOVE_CHILD" || exit 9
printf '%s\n' '{"method":"thread/deleted","params":{"threadId":"`+deleteTestID+`"}}' '`+tc.reply+`'
`)
			err = NewSessionRepository(home).DeleteSession(t.Context(), deleteTestID)
			if (err != nil) != tc.wantErr {
				t.Fatalf("DeleteSession returned %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestSessionDeleteRejectsForeignSQLiteHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_SQLITE_HOME", t.TempDir())
	writeDeleteRollout(t, home, "sessions/rollout-2026-12-03T09-00-00-"+deleteTestID+".jsonl", deleteTestID, `"cli"`)
	marker := filepath.Join(t.TempDir(), "launched")
	t.Setenv("STARTED_MARKER", marker)
	fakeCodex(t, `: > "$STARTED_MARKER"`)
	if err := NewSessionRepository(home).DeleteSession(t.Context(), deleteTestID); err == nil {
		t.Fatal("DeleteSession accepted foreign SQLite state")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("native app-server launched for foreign SQLite state: %v", err)
	}
}

func TestSessionDeleteRejectsRedirectedStateDatabase(t *testing.T) {
	home, elsewhere := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_SQLITE_HOME", "")
	if err := os.Symlink(filepath.Join(elsewhere, "state_5.sqlite"), filepath.Join(home, "state_5.sqlite")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	writeDeleteRollout(t, home, "sessions/rollout-2026-12-03T09-00-00-"+deleteTestID+".jsonl", deleteTestID, `"cli"`)
	marker := filepath.Join(elsewhere, "launched")
	t.Setenv("STARTED_MARKER", marker)
	fakeCodex(t, `: > "$STARTED_MARKER"`)
	if err := NewSessionRepository(home).DeleteSession(t.Context(), deleteTestID); err == nil {
		t.Fatal("DeleteSession accepted a redirected state file")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("app-server launched with a redirected state file: %v", err)
	}
}

func TestSessionDeleteRejectsUnverifiedTargetsBeforeStartingProvider(t *testing.T) {
	for _, tc := range []struct {
		name, id, metadataID, source string
		wantErr                      error
	}{
		{"not a native UUID", "../" + deleteTestID, "", "", nil},
		{"missing", deleteTestID, "", "", ports.ErrSessionNotFound},
		{"subagent without a parent", deleteTestID, deleteTestID, `"subagent"`, nil},
		{"filename does not own the thread", deleteTestID, "019ae12f-3039-7520-8000-31265b4c2461", `"cli"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.metadataID != "" {
				writeDeleteRollout(t, home, "sessions/2026/12/03/rollout-2026-12-03T09-00-00-"+deleteTestID+".jsonl", tc.metadataID, tc.source)
			}
			marker := filepath.Join(t.TempDir(), "launched")
			t.Setenv("STARTED_MARKER", marker)
			fakeCodex(t, `: > "$STARTED_MARKER"`)
			err := NewSessionRepository(home).DeleteSession(t.Context(), tc.id)
			if err == nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("DeleteSession returned %v, want rejection (%v)", err, tc.wantErr)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("native app-server launched for unverified target: %v", err)
			}
		})
	}
}
