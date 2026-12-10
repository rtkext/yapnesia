package opencode

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/infrastructure/providerconfig"
)

var (
	deletionID      = regexp.MustCompile(`^ses_[A-Za-z0-9_-]+$`)
	deletionVersion = regexp.MustCompile(`^(?:opencode )?v?2\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.+-]+)?$`)
)

func (r *SessionRepository) DeleteSession(ctx context.Context, id string) error {
	if !deletionID.MatchString(id) {
		return ports.ErrSessionNotFound
	}
	store := &SessionRepository{legacyRoot: r.legacyRoot}
	var info os.FileInfo
	if r.path != "" && r.path != ":memory:" {
		path, err := filepath.Abs(r.path)
		if err != nil {
			return err
		}
		path, err = filepath.EvalSymlinks(path)
		switch {
		case err == nil:
			info, err = os.Stat(path)
			if err != nil {
				return err
			}
			store.path = path
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	db, schema, err := store.openHistory(ctx)
	if err != nil {
		return err
	}
	if schema == sqliteLegacy {
		return errors.New("native deletion is not supported for OpenCode legacy JSON history")
	}
	if db == nil {
		return ports.ErrSessionNotFound
	}
	defer db.Close()
	if schema != sqliteV2 {
		return errors.New("native deletion requires OpenCode V2 SQLite history")
	}
	path := store.path

	// The shared service can be attached to a different store.
	binary := cmp.Or(r.binary, "opencode")
	deleteCmd := exec.CommandContext(ctx, binary, "session", "delete", "--standalone", id)
	env := append(os.Environ(), "OPENCODE_DB="+path)
	dataHome := os.Getenv("XDG_DATA_HOME")
	if r.overrideSessions && r.dataHome != "" {
		dataHome = r.dataHome
	}
	if dataHome != "" {
		absolute, err := filepath.Abs(dataHome)
		if err != nil {
			return err
		}
		env = append(env, "XDG_DATA_HOME="+absolute)
	}
	deleteCmd.Dir = filepath.VolumeName(path) + string(filepath.Separator)
	deleteCmd.Env = env
	version := providerconfig.ProbeVersion(ctx, binary, deleteCmd.Dir, env)
	if version == "" {
		return errors.New("could not check OpenCode executable version")
	}
	if !deletionVersion.MatchString(version) {
		return errors.New("native deletion requires the OpenCode V2 executable")
	}

	ids, err := deletionTree(ctx, db, id)
	if err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	if !sameStoreFile(r.path, info) || !sameStoreFile(path, info) {
		return errors.New("OpenCode SQLite store changed before deletion")
	}
	if err := deleteCmd.Run(); err != nil {
		return fmt.Errorf("opencode session delete: %w", err)
	}

	if !sameStoreFile(r.path, info) || !sameStoreFile(path, info) {
		return errors.New("cannot verify deletion: OpenCode SQLite store changed")
	}
	db, afterSchema, err := store.openStorage(ctx)
	if err != nil {
		return fmt.Errorf("verify OpenCode deletion: %w", err)
	}
	if db == nil {
		return errors.New("cannot verify deletion: OpenCode SQLite store is unavailable")
	}
	defer db.Close()
	if afterSchema != schema {
		return errors.New("cannot verify deletion: OpenCode SQLite format changed")
	}
	for _, target := range ids {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM session_v2 WHERE id=?)", target).Scan(&exists); err != nil {
			return fmt.Errorf("verify OpenCode deletion: %w", err)
		}
		if exists {
			return errors.New("OpenCode session or a subagent still exists")
		}
	}
	return nil
}

func sameStoreFile(path string, original os.FileInfo) bool {
	current, err := os.Stat(path)
	return err == nil && os.SameFile(original, current)
}

const deletionTreeQuery = `WITH RECURSIVE tree(id) AS (
	SELECT ? UNION SELECT s.id FROM session_v2 s JOIN tree t ON s.parent_id=t.id
) `

func deletionTree(ctx context.Context, db *sql.DB, id string) ([]string, error) {
	var parent string
	err := db.QueryRowContext(ctx, "SELECT coalesce(parent_id,'') FROM session_v2 WHERE id=?", id).Scan(&parent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ports.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	if parent != "" && parent != id {
		return nil, errors.New("cannot delete an OpenCode subagent directly")
	}
	// The native V2 operation does not remove migrated copies in the V1 table.
	var hasV1Table bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='session')").Scan(&hasV1Table); err != nil {
		return nil, err
	}
	if hasV1Table {
		var hasV1Copy bool
		if err := db.QueryRowContext(ctx, deletionTreeQuery+
			"SELECT EXISTS(SELECT 1 FROM session JOIN tree USING(id))", id).Scan(&hasV1Copy); err != nil {
			return nil, err
		}
		if hasV1Copy {
			return nil, errors.New("session or a subagent has a V1 copy that OpenCode V2 cannot delete")
		}
	}
	rows, err := db.QueryContext(ctx, deletionTreeQuery+"SELECT id FROM tree", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var target string
		if err := rows.Scan(&target); err != nil {
			return nil, err
		}
		ids = append(ids, target)
	}
	return ids, rows.Err()
}
