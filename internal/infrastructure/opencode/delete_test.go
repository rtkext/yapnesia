package opencode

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

	"yapnesia/internal/application/ports"
)

func TestDeleteSessionOpenCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executable uses /bin/sh")
	}
	for _, tc := range []struct {
		name, version, id, action string
		v2, legacy, invoked       bool
		retarget, duplicateV1     bool
		wantError                 string
	}{
		{name: "V2", version: "opencode v2.0.19", id: "ses_main", v2: true, invoked: true},
		{name: "V2 native no-op", version: "opencode v2.0.19", id: "ses_main", v2: true, invoked: true, action: "skip", wantError: "still exists"},
		{name: "V2 partial cascade", version: "opencode v2.0.19", id: "ses_main", v2: true, invoked: true, action: "main-only", wantError: "still exists"},
		{name: "V2 executable against V1 store", version: "opencode v2.0.19", id: "ses_main", wantError: "SQLite"},
		{name: "V1 executable against V2 store", version: "1.14.20", id: "ses_main", v2: true, wantError: "V2 executable"},
		{name: "oversized version output", version: "opencode v2.0.19\n" + strings.Repeat("x", 5000), id: "ses_main", v2: true, wantError: "check OpenCode executable version"},
		{name: "migrated descendant has V1 copy", version: "opencode v2.0.19", id: "ses_main", v2: true, duplicateV1: true, wantError: "V1 copy"},
		{name: "file history", id: "ses_main", legacy: true, wantError: "legacy"},
		{name: "prefix", version: "opencode v2.0.19", id: "ses_mai", v2: true, wantError: ports.ErrSessionNotFound.Error()},
		{name: "subagent", version: "opencode v2.0.19", id: "ses_child", v2: true, wantError: "subagent"},
		{name: "configured path changed during version probe", version: "opencode v2.0.19", id: "ses_main", v2: true, retarget: true, wantError: "changed before deletion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r *SessionRepository
			switch {
			case tc.legacy:
				r = &SessionRepository{legacyRoot: t.TempDir()}
				if err := os.Mkdir(filepath.Join(r.legacyRoot, "session"), 0700); err != nil {
					t.Fatal(err)
				}
			case tc.v2:
				db, path := fixture(t, false)
				execute(t, db, "UPDATE session_v2 SET id='ses_'||id,parent_id=CASE WHEN parent_id='' THEN '' ELSE 'ses_'||parent_id END")
				if tc.duplicateV1 {
					execute(t, db, "CREATE TABLE session(id TEXT PRIMARY KEY); INSERT INTO session VALUES('ses_child')")
				}
				r = NewSessionRepository(path)
			default:
				_, r = v1RepositoryFixture(t)
			}
			dir := t.TempDir()
			invoked := filepath.Join(dir, "invoked")
			if tc.retarget {
				_, alternate := v1RepositoryFixture(t)
				link := filepath.Join(dir, "selected.db")
				if err := os.Symlink(r.path, link); err != nil {
					t.Fatal(err)
				}
				r = NewSessionRepository(link)
				t.Setenv("YAPNESIA_TEST_ALTERNATE_DB", alternate.path)
				t.Setenv("YAPNESIA_TEST_DB_LINK", link)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			script := `#!/bin/sh
if [ "$1" = "--version" ] && [ "$#" = 1 ]; then
	if [ -n "$YAPNESIA_TEST_ALTERNATE_DB" ]; then
		/bin/ln -sf "$YAPNESIA_TEST_ALTERNATE_DB" "$YAPNESIA_TEST_DB_LINK" || exit 1
	fi
	printf '%s\n' "$YAPNESIA_TEST_VERSION"
	exit 0
fi
printf '%s\n' "$@" > "$YAPNESIA_TEST_INVOKED"
exec "$YAPNESIA_TEST_EXE" -test.run '^TestOpenCodeDeleteExecutable$' -- "$@" > "$YAPNESIA_TEST_INVOKED.out" 2>&1
`
			if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			t.Setenv("OPENCODE_DB", filepath.Join(dir, "wrong-store.db"))
			t.Setenv("XDG_DATA_HOME", dir)
			t.Setenv("YAPNESIA_TEST_EXE", exe)
			t.Setenv("YAPNESIA_TEST_VERSION", tc.version)
			t.Setenv("YAPNESIA_TEST_INVOKED", invoked)
			t.Setenv("YAPNESIA_TEST_DB", r.path)
			t.Setenv("YAPNESIA_TEST_DELETE_ACTION", tc.action)
			err = r.DeleteSession(t.Context(), tc.id)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				native, _ := os.ReadFile(invoked + ".out")
				t.Fatalf("DeleteSession() = %v, want %q: %s", err, tc.wantError, native)
			}
			b, err := os.ReadFile(invoked)
			if tc.invoked {
				want := []string{"session", "delete", "--standalone", tc.id}
				if err != nil || !slices.Equal(strings.Fields(string(b)), want) {
					t.Fatalf("native arguments = %q, %v; want %q", b, err, want)
				}
				if _, err := r.Get(t.Context(), "ses_empty"); err != nil {
					t.Fatalf("unrelated session disappeared: %v", err)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected native invocation: %q, %v", b, err)
			}
		})
	}
}

func TestOpenCodeDeleteExecutable(t *testing.T) {
	path := os.Getenv("YAPNESIA_TEST_DB")
	if len(os.Args) < 6 || path == "" {
		return
	}
	wanted, wantErr := os.Stat(path)
	actual, actualErr := os.Stat(os.Getenv("OPENCODE_DB"))
	if wantErr != nil || actualErr != nil || !os.SameFile(wanted, actual) {
		t.Fatalf("native operation targeted %q (%v), not %q (%v)", os.Getenv("OPENCODE_DB"), actualErr, path, wantErr)
	}
	action := os.Getenv("YAPNESIA_TEST_DELETE_ACTION")
	if action == "skip" {
		return
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id := os.Args[len(os.Args)-1]
	execute(t, db, "DELETE FROM session_v2 WHERE id=?", id)
	if action != "main-only" {
		execute(t, db, "DELETE FROM session_v2 WHERE parent_id=?", id)
	}
}
