package antigravity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func (r *Repository) DeleteSession(ctx context.Context, id string) error {
	if r.source != entity.SessionSourceAntigravityCLI {
		return errors.New("deletion is only supported for Antigravity CLI")
	}
	if !validSessionID(id) {
		return errors.New("Antigravity CLI deletion requires a full conversation UUID")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(home) || filepath.Clean(r.home) != filepath.Join(home, ".gemini", "antigravity-cli") {
		return errors.New("Antigravity CLI history does not match the current user home")
	}
	dirInfo, err := os.Lstat(r.home)
	if err != nil {
		return err
	}
	if !dirInfo.IsDir() {
		return errors.New("Antigravity CLI store is not a real directory")
	}
	c, err := openStore(ctx, r.home)
	if err != nil {
		return err
	}
	if c == nil {
		return ports.ErrSessionNotFound
	}
	defer c.close()
	var parent string
	var depth int
	err = c.db.QueryRowContext(ctx, `SELECT coalesce(parent_conversation_id,''),coalesce(nesting_depth,0)
		FROM conversation_summaries WHERE conversation_id=?`, id).Scan(&parent, &depth)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ErrSessionNotFound
	}
	if err != nil {
		return err
	}
	if depth > 0 || (parent != "" && parent != id) {
		return errors.New("cannot delete an Antigravity CLI subagent directly")
	}
	conversations, err := c.root.Lstat("conversations")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if conversations == nil || !conversations.IsDir() {
		return errors.New("Antigravity CLI conversation database directory is unavailable")
	}
	db, err := regularFile(c.root, conversationDatabase(id))
	if err != nil {
		return err
	}
	if db == nil {
		return errors.New("this Antigravity CLI session has no native conversation database")
	}
	ids, err := conversationTree(ctx, c, id)
	if err != nil {
		return err
	}
	// The native operation also cleans pre-compaction backups. Do not follow a
	// redirected root into another profile's backups or conversation databases.
	backupPath := filepath.Join(r.home, "conversations_precompact")
	backups, err := os.Lstat(backupPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if backups != nil && !backups.IsDir() {
		return errors.New("Antigravity CLI backup store is not a real directory")
	}
	if !sameStoreEntry(r.home, dirInfo) ||
		!sameStoreEntry(filepath.Join(r.home, "conversations"), conversations) ||
		!sameStoreEntry(filepath.Join(r.home, conversationDatabase(id)), db) {
		return errors.New("Antigravity CLI store changed before deletion")
	}

	cmd := exec.CommandContext(ctx, r.binary, "conversations", "clean", "--yes", id)
	cmd.Dir = home
	homeVar := "HOME"
	if runtime.GOOS == "windows" {
		homeVar = "USERPROFILE"
	}
	cmd.Env = append(os.Environ(), homeVar+"="+home)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("agy conversations clean: %w", err)
	}

	if !sameStoreEntry(r.home, dirInfo) || !sameStoreEntry(filepath.Join(r.home, "conversations"), conversations) {
		return errors.New("cannot verify deletion: Antigravity CLI store changed")
	}
	after, err := openStore(ctx, r.home)
	if err != nil {
		return fmt.Errorf("verify Antigravity CLI deletion: %w", err)
	}
	if after == nil {
		return errors.New("cannot verify deletion: Antigravity CLI catalog is unavailable")
	}
	defer after.close()
	for _, target := range ids {
		var exists bool
		if err := after.db.QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM conversation_summaries WHERE conversation_id=?)", target).Scan(&exists); err != nil {
			return fmt.Errorf("verify Antigravity CLI deletion: %w", err)
		}
		// Brain snapshots and user-facing artifacts are not the native conversation database.
		db, err := regularFile(after.root, conversationDatabase(target))
		if err != nil {
			return fmt.Errorf("verify Antigravity CLI deletion: %w", err)
		}
		if exists || db != nil {
			return errors.New("Antigravity CLI conversation or a subagent still exists (it may be active)")
		}
	}
	return nil
}

func sameStoreEntry(path string, original fs.FileInfo) bool {
	current, err := os.Lstat(path)
	return err == nil && os.SameFile(original, current)
}

func conversationDatabase(id string) string { return filepath.Join("conversations", id+".db") }

func conversationTree(ctx context.Context, c *catalog, id string) ([]string, error) {
	rows, err := c.db.QueryContext(ctx, `WITH RECURSIVE tree(id) AS (
		SELECT ? UNION SELECT s.conversation_id FROM conversation_summaries s JOIN tree t ON s.parent_conversation_id=t.id
	) SELECT id FROM tree`, id)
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
		if !validSessionID(target) {
			return nil, errors.New("invalid UUID in Antigravity CLI conversation tree")
		}
		ids = append(ids, target)
	}
	return ids, rows.Err()
}
