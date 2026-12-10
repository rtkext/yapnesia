package codex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type SessionRepository struct {
	home        string
	binary      string
	pinHome     bool
	indexTitles indexTitleCache
}

func NewSessionRepository(home string) *SessionRepository {
	return &SessionRepository{home: home, binary: "codex"}
}

func (*SessionRepository) Source() entity.SessionSource {
	return entity.SessionSourceCodex
}

type catalogEntry struct {
	metadata     entity.SessionMetadata
	path         string
	modified     time.Time
	housekeeping bool
}

func (e catalogEntry) preferredTo(other catalogEntry) bool {
	active := strings.HasPrefix(e.path, "sessions/")
	if active != strings.HasPrefix(other.path, "sessions/") {
		return active
	}
	if e.modified.Equal(other.modified) {
		return e.path < other.path
	}
	return e.modified.After(other.modified)
}

func (r *SessionRepository) openHome(ctx context.Context) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(r.home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return root, err
}

// A nil name map keeps the lookup path header-only for inspection.
func catalog(ctx context.Context, root *os.Root, names map[string]string) (map[string]catalogEntry, error) {
	files, err := sessionfiles.Scan(ctx, root, []string{"sessions", "archived_sessions"}, isRollout, func(ctx context.Context, path string) (catalogEntry, error) {
		return readCatalogEntry(ctx, root, path, names)
	})
	return preferredCatalog(files), err
}

func preferredCatalog(files []catalogEntry) map[string]catalogEntry {
	preferred := make(map[string]catalogEntry, len(files))
	for _, entry := range files {
		id := entry.metadata.Ref.ID
		if id == "" {
			continue
		}
		if current, found := preferred[id]; !found || entry.preferredTo(current) {
			preferred[id] = entry
		}
	}
	return preferred
}

func isRollout(name string) bool {
	return strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
}

func (r *SessionRepository) List(ctx context.Context) ([]entity.SessionMetadata, error) {
	root, err := r.openHome(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()

	files, err := catalog(ctx, root, threadNames(ctx, root))
	if err != nil {
		return nil, err
	}
	// Keep the full parent chain of visible sessions, even when a parent only has metadata.
	for _, entry := range files {
		if entry.housekeeping {
			continue
		}
		for parent := entry.metadata.ParentRef; parent.Source == r.Source() && parent.ID != ""; {
			ancestor, ok := files[parent.ID]
			if !ok || !ancestor.housekeeping {
				break
			}
			ancestor.housekeeping = false
			files[parent.ID] = ancestor
			parent = ancestor.metadata.ParentRef
		}
	}
	result := make([]entity.SessionMetadata, 0, len(files))
	for _, entry := range files {
		if !entry.housekeeping {
			result = append(result, entry.metadata)
		}
	}
	slices.SortFunc(result, entity.CompareSessionMetadata)
	return result, nil
}

func (r *SessionRepository) Get(ctx context.Context, id string) (entity.SessionInspection, error) {
	inspection, err := r.Refresh(ctx, id, "")
	if err != nil {
		return entity.SessionInspection{}, err
	}
	return *inspection, nil
}

func (r *SessionRepository) GetLocated(ctx context.Context, id, path string) (entity.SessionInspection, error) {
	if !validIndexPath(path, isRollout) {
		return entity.SessionInspection{}, errors.New("invalid Codex session locator")
	}
	root, err := r.openHome(ctx)
	if err != nil {
		return entity.SessionInspection{}, err
	}
	if root == nil {
		return entity.SessionInspection{}, fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
	}
	defer root.Close()
	return readInspection(ctx, root, path, id)
}

func (r *SessionRepository) Refresh(ctx context.Context, id, revision string) (*entity.SessionInspection, error) {
	root, err := r.openHome(ctx)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
	}
	defer root.Close()

	path, _, known := strings.Cut(revision, "\x00")
	if known && validIndexPath(path, isRollout) {
		info, err := root.Lstat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err == nil && info.Mode().IsRegular() {
			if revision == rolloutRevision(path, id, info.Size(), info.ModTime()) {
				return nil, nil
			}
		} else {
			path = ""
		}
	} else {
		path = ""
	}
	if path == "" {
		files, err := catalog(ctx, root, nil)
		if err != nil {
			return nil, err
		}
		file, found := files[id]
		if !found {
			return nil, fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
		}
		path = file.path
	}
	inspection, err := inspect(ctx, root, path, id)
	if err != nil {
		return nil, err
	}
	return &inspection, nil
}

func rolloutRevision(path, id string, size int64, modified time.Time) string {
	return fmt.Sprintf("%s\x00%s\x00%d\x00%d", path, id, size, modified.UnixNano())
}

func inspect(ctx context.Context, root *os.Root, path, id string) (entity.SessionInspection, error) {
	inspection, err := readInspection(ctx, root, path, id)
	if !errors.Is(err, fs.ErrNotExist) {
		return inspection, err
	}

	// Codex can move the selected file to archived_sessions after discovery.
	files, err := catalog(ctx, root, nil)
	if err != nil {
		return entity.SessionInspection{}, err
	}
	if file, found := files[id]; found {
		inspection, err = readInspection(ctx, root, file.path, id)
		if !errors.Is(err, fs.ErrNotExist) {
			return inspection, err
		}
	}
	return entity.SessionInspection{}, fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
}

func readInspection(ctx context.Context, root *os.Root, path, id string) (entity.SessionInspection, error) {
	var inspection entity.SessionInspection
	var latest time.Time
	info, err := sessionfiles.ReadLines(ctx, root, path, func(line []byte, terminated bool) (bool, error) {
		record, ok, err := decodeRecord(line, terminated)
		if err != nil || !ok {
			return true, err
		}
		latest = later(latest, timestamp(record.Timestamp))
		if inspection.Metadata.Ref.ID == "" {
			metadata, err := record.metadata()
			if err != nil {
				return false, err
			}
			if metadata.Ref.ID != id {
				return false, fmt.Errorf("session changed: expected ID %q, got %q", id, metadata.Ref.ID)
			}
			inspection.Metadata = metadata
			return true, nil
		}
		switch record.Type {
		case "turn_context":
			if inspection.Metadata.Model == "" {
				var turn struct{ Model string }
				if err := decodePayload(record, &turn); err != nil {
					return false, err
				}
				inspection.Metadata.Model = turn.Model
			}
		case "response_item":
			entry, include, err := record.entry()
			if err != nil {
				return false, err
			}
			if include {
				inspection.Entries = append(inspection.Entries, entry)
			}
		}
		return true, nil
	})
	if err != nil {
		return entity.SessionInspection{}, err
	}
	if inspection.Metadata.Ref.ID == "" {
		return entity.SessionInspection{}, fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
	}
	inspection.Metadata.SizeBytes = info.Size()
	inspection.Metadata.ModifiedAt = activityTime(path, inspection.Metadata.StartedAt, latest, info.ModTime())
	inspection.Revision = rolloutRevision(path, id, info.Size(), info.ModTime())
	return inspection, nil
}

func activityTime(path string, started, sampled, mtime time.Time) time.Time {
	latest := later(started, sampled)
	if latest.IsZero() {
		latest = mtime
	}
	name := strings.TrimPrefix(filepath.Base(path), "rollout-")
	const layout = "2006-01-02T15-04-05"
	if len(name) > len(layout) && name[len(layout)] == '-' {
		if fromName, err := time.ParseInLocation(layout, name[:len(layout)], time.Local); err == nil {
			latest = later(latest, fromName)
		}
	}
	return latest
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
