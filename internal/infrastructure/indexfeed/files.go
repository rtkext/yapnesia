package indexfeed

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
)

// FilePage enumerates a bounded page of matching regular files. It visits
// directories in the given order and names in descending order within each.
// The cursor is the last returned path, even if it has since disappeared.
// A full page can report more work; the following page may then be empty.
func FilePage(ctx context.Context, root *os.Root, dirs []string, after string, limit int, match func(path string) bool) ([]string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if limit <= 0 {
		return nil, false, errors.New("file index page limit must be positive")
	}
	var paths []string
	var visit func(dir, cursor string) error
	visit = func(dir, cursor string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := fs.ReadDir(root.FS(), dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		head, tail, nested := strings.Cut(cursor, "/")
		for i := len(entries) - 1; i >= 0 && len(paths) < limit; i-- {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := entries[i]
			name := entry.Name()
			if head != "" && (name > head || name == head && (!nested || !entry.IsDir())) {
				continue
			}
			path := dir + "/" + name
			if entry.IsDir() {
				childCursor := ""
				if name == head {
					childCursor = tail
				}
				if err := visit(path, childCursor); err != nil {
					return err
				}
			} else if entry.Type().IsRegular() && match(path) {
				paths = append(paths, path)
			}
		}
		return nil
	}

	if after != "" && !fs.ValidPath(after) {
		return nil, false, errors.New("invalid file index cursor path")
	}
	ready := after == ""
	for _, dir := range dirs {
		cursor := ""
		if !ready {
			var ok bool
			cursor, ok = strings.CutPrefix(after, dir+"/")
			if !ok {
				continue
			}
			ready = true
		}
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if !info.IsDir() {
			continue
		}
		if err := visit(dir, cursor); err != nil {
			return nil, false, err
		}
		if len(paths) == limit {
			return paths, true, nil
		}
	}
	if !ready {
		return nil, false, errors.New("file index cursor is outside the configured directories")
	}
	return paths, false, nil
}
