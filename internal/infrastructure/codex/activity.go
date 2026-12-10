package codex

import (
	"context"
	"os"
	"time"
)

func (r *SessionRepository) LastPromptAt(ctx context.Context) time.Time {
	if ctx.Err() != nil {
		return time.Time{}
	}
	root, err := os.OpenRoot(r.home)
	if err != nil {
		return time.Time{}
	}
	defer root.Close()
	if info, err := root.Lstat("history.jsonl"); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return info.ModTime()
	}
	return time.Time{}
}
