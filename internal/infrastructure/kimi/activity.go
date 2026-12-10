package kimi

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"time"
)

func (r *SessionRepository) LastPromptAt(ctx context.Context) time.Time {
	root, err := os.OpenRoot(r.home)
	if err != nil {
		return time.Time{}
	}
	defer root.Close()
	history, err := fs.ReadDir(root.FS(), "user-history")
	if err != nil {
		return time.Time{}
	}
	var latest time.Time
	for _, entry := range history {
		if ctx.Err() != nil {
			return time.Time{}
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Size() > 0 && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}
