package codex

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/indexfeed"
)

func (r *SessionRepository) IndexScope() entity.SessionIndexScope {
	return indexfeed.Scope(r.Source(), r.home)
}

type indexTitleCache struct {
	mu    sync.Mutex
	file  fs.FileInfo
	names map[string]string
}

func (c *indexTitleCache) load(ctx context.Context, root *os.Root) map[string]string {
	info, err := root.Lstat(threadNameJournal)
	if err != nil || !info.Mode().IsRegular() {
		return map[string]string{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.file != nil && os.SameFile(info, c.file) && info.Size() == c.file.Size() && info.ModTime().Equal(c.file.ModTime()) {
		return c.names
	}
	names, read, err := readThreadNames(ctx, root)
	if err != nil {
		clear(names)
		return names
	}
	c.file, c.names = read, names
	return names
}

func (r *SessionRepository) ReadCatalogBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	var names map[string]string
	return readIndexBatch(ctx, r, cursor, limit, entity.SessionIndexCatalog, isRollout, func(root *os.Root, state *indexState, path, deferredID string) (row entity.IndexedSession, id string, err error) {
		if names == nil {
			names = r.indexTitles.load(ctx, root)
		}
		entry, err := readCatalogEntry(ctx, root, path, names)
		ref := entry.metadata.Ref
		if err != nil || ref.ID == "" {
			return row, "", err
		}
		if deferredID != "" {
			if ref.ID != deferredID {
				return row, "", nil // The candidate changed after discovery.
			}
		} else {
			if !state.prefers(entry) {
				return row, "", nil
			}
			location := indexLocationFrom(entry)
			location.Housekeeping, location.Parent = entry.housekeeping, entry.metadata.ParentRef.ID
			previous, known := state.Preferred[ref.ID]
			state.Preferred[ref.ID] = location
			if entry.housekeeping {
				if known && !previous.Housekeeping {
					if state.withdrawn == nil {
						state.withdrawn = make(map[string]bool)
					}
					state.withdrawn[ref.ID] = true
				}
				return row, "", nil
			}
		}
		return entity.IndexedSession{
			Metadata: entry.metadata, Locator: path,
			Revision: fmt.Sprintf("%s:%x", entry.indexRevision(), sha256.Sum256([]byte(entry.metadata.Title))),
		}, ref.ID, nil
	})
}

func (r *SessionRepository) ReadTranscriptBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return readIndexBatch(ctx, r, cursor, limit, entity.SessionIndexTranscript, isRollout, func(root *os.Root, state *indexState, path, _ string) (row entity.IndexedTranscript, id string, err error) {
		entry, err := readCatalogEntry(ctx, root, path, nil)
		ref := entry.metadata.Ref
		if err != nil || ref.ID == "" || !state.prefers(entry) {
			return row, "", err
		}
		inspection, err := readInspection(ctx, root, path, ref.ID)
		if errors.Is(err, fs.ErrNotExist) {
			return row, "", nil // A move can be picked up at the archive path.
		}
		if err != nil {
			return row, "", err
		}
		state.Preferred[ref.ID] = indexLocationFrom(entry)
		return entity.IndexedTranscript{
			Ref: ref, Revision: inspection.Revision, Entries: inspection.Entries,
		}, ref.ID, nil
	})
}

func (r *SessionRepository) ReadTokenUsageBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
	until := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) // Include the complete retained history.
	return readIndexBatch(ctx, r, cursor, limit, entity.SessionIndexTokenUsage, isTokenRollout, func(root *os.Root, state *indexState, path, deferredID string) (row entity.IndexedTokenUsage, id string, err error) {
		var events []entity.TokenUsageEvent
		file, err := readAvailableTokenRollout(ctx, root, path, time.Time{}, until, &events)
		ref := file.entry.metadata.Ref
		if err != nil || ref.ID == "" {
			return row, "", err
		}
		if deferredID == "" {
			if !state.prefers(file.entry) {
				return row, "", nil
			}
			location := indexLocationFrom(file.entry)
			location.NeedsParent = len(file.pending) != 0
			state.Preferred[ref.ID] = location
			if location.NeedsParent {
				return row, "", nil // Wait until the preferred parent has been discovered.
			}
		} else if ref.ID != deferredID {
			return row, "", nil
		}
		if file.issue != nil {
			return row, "", file.issue
		}
		revision := file.entry.indexRevision()
		if len(file.pending) != 0 {
			var parent tokenRollout
			if location, ok := state.Preferred[file.fork]; ok && file.fork != ref.ID {
				if !validIndexPath(location.Path, isTokenRollout) {
					return row, "", errors.New("invalid Codex index parent path")
				}
				parent, err = readAvailableTokenRollout(ctx, root, location.Path, time.Time{}, until, nil)
				if err != nil {
					return row, "", err
				}
				if parent.entry.metadata.Ref.ID != file.fork {
					parent = tokenRollout{}
				}
				if parent.issue != nil {
					return row, "", parent.issue
				}
				if parent.entry.metadata.Ref.ID != "" {
					revision += "\x00parent\x00" + parent.entry.indexRevision()
				}
			}
			if err := file.mergeFork(parent); err != nil {
				// Do not replace a complete snapshot when inherited counters cannot be identified.
				return row, "", nil
			}
		}
		slices.SortStableFunc(events, func(a, b entity.TokenUsageEvent) int { return a.At.Compare(b.At) })
		return entity.IndexedTokenUsage{
			Ref: ref, Revision: revision, Events: events,
		}, ref.ID, nil
	})
}

type indexLocation struct {
	Path         string `json:"p"`
	Modified     int64  `json:"m"`
	Housekeeping bool   `json:"h,omitempty"`
	Parent       string `json:"a,omitempty"`
	NeedsParent  bool   `json:"f,omitempty"`
}

type indexState struct {
	Pass      uint64                   `json:"pass"`
	After     string                   `json:"after,omitempty"`
	Complete  bool                     `json:"complete,omitempty"`
	Preferred map[string]indexLocation `json:"preferred,omitempty"`
	Deferred  []string                 `json:"deferred,omitempty"`
	withdrawn map[string]bool
}

func (entry catalogEntry) indexRevision() string {
	return rolloutRevision(entry.path, entry.metadata.Ref.ID, entry.metadata.SizeBytes, entry.modified)
}

func indexLocationFrom(entry catalogEntry) indexLocation {
	return indexLocation{Path: entry.path, Modified: entry.modified.UnixNano()}
}

func (state *indexState) prefers(entry catalogEntry) bool {
	old, ok := state.Preferred[entry.metadata.Ref.ID]
	return !ok || entry.preferredTo(catalogEntry{path: old.Path, modified: time.Unix(0, old.Modified)})
}

// Housekeeping parents and legacy forks need a second read once discovery has
// found their dependencies. The checkpoint holds paths, never transcript bodies.
func (state *indexState) deferReads(projection entity.SessionIndexProjection) {
	switch projection {
	case entity.SessionIndexCatalog:
		ancestors := make(map[string]bool)
		for _, seen := range state.Preferred {
			if seen.Housekeeping {
				continue
			}
			for id := seen.Parent; id != "" && !ancestors[id]; {
				parent, ok := state.Preferred[id]
				if !ok || !parent.Housekeeping {
					break
				}
				ancestors[id] = true
				id = parent.Parent
			}
		}
		for id := range ancestors {
			state.Deferred = append(state.Deferred, id)
		}
	case entity.SessionIndexTokenUsage:
		for id, location := range state.Preferred {
			if location.NeedsParent {
				state.Deferred = append(state.Deferred, id)
			}
		}
	}
	slices.Sort(state.Deferred)
}

func validIndexPath(path string, match func(string) bool) bool {
	return fs.ValidPath(path) && filepath.IsLocal(path) && !strings.Contains(path, "\\") &&
		(strings.HasPrefix(path, "sessions/") || strings.HasPrefix(path, "archived_sessions/")) &&
		match(filepath.Base(path))
}

func readIndexBatch[T any](
	ctx context.Context,
	repo *SessionRepository,
	cursor entity.SessionIndexCursor,
	limit int,
	projection entity.SessionIndexProjection,
	match func(string) bool,
	read func(*os.Root, *indexState, string, string) (T, string, error),
) (entity.SessionIndexBatch[T], error) {
	var batch entity.SessionIndexBatch[T]
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	if limit <= 0 {
		return batch, fmt.Errorf("invalid Codex index batch limit: %d", limit)
	}
	scope := repo.IndexScope()
	state, err := indexfeed.DecodeCursor[indexState](cursor, scope, projection)
	if err != nil {
		return batch, err
	}
	if state.Complete || cursor == "" {
		state = indexState{Pass: state.Pass + 1}
	}
	if state.After != "" && !validIndexPath(state.After, match) {
		return batch, errors.New("invalid Codex index traversal path")
	}
	if state.Preferred == nil {
		state.Preferred = make(map[string]indexLocation)
	}
	positions := make(map[string]int)
	appendRow := func(root *os.Root, path, onlyID string) error {
		row, id, err := read(root, &state, path, onlyID)
		if err != nil || id == "" {
			return err
		}
		if position, ok := positions[id]; ok {
			batch.Upserts[position] = row
		} else {
			positions[id] = len(batch.Upserts)
			batch.Upserts = append(batch.Upserts, row)
		}
		return nil
	}
	root, err := repo.openHome(ctx)
	if err != nil {
		return batch, err
	}
	if root != nil {
		defer root.Close()
		if len(state.Deferred) != 0 {
			n := min(limit, len(state.Deferred))
			for _, id := range state.Deferred[:n] {
				location := state.Preferred[id]
				if !validIndexPath(location.Path, match) {
					return entity.SessionIndexBatch[T]{}, errors.New("invalid Codex index deferred path")
				}
				if err := appendRow(root, location.Path, id); err != nil {
					return entity.SessionIndexBatch[T]{}, err
				}
			}
			state.Deferred = state.Deferred[n:]
			batch.HasMore = len(state.Deferred) != 0
		} else {
			paths, more, err := indexfeed.FilePage(ctx, root, []string{"sessions", "archived_sessions"}, state.After, limit, func(path string) bool {
				return validIndexPath(path, match)
			})
			if err != nil {
				return batch, err
			}
			for _, path := range paths {
				if err := appendRow(root, path, ""); err != nil {
					return entity.SessionIndexBatch[T]{}, err
				}
				state.After = path
			}
			if !more {
				state.deferReads(projection)
			}
			batch.HasMore = more || len(state.Deferred) != 0
		}
	}
	if err := ctx.Err(); err != nil {
		return entity.SessionIndexBatch[T]{}, err
	}
	if len(state.withdrawn) != 0 {
		suppressed := make([]bool, len(batch.Upserts))
		for id := range state.withdrawn {
			if !state.Preferred[id].Housekeeping {
				continue
			}
			batch.Removed = append(batch.Removed, entity.SessionRef{Source: repo.Source(), ID: id})
			if i, ok := positions[id]; ok {
				suppressed[i] = true
			}
		}
		upserts := batch.Upserts[:0]
		for i, row := range batch.Upserts {
			if !suppressed[i] {
				upserts = append(upserts, row)
			}
		}
		batch.Upserts = upserts
		slices.SortFunc(batch.Removed, func(a, b entity.SessionRef) int { return strings.Compare(a.ID, b.ID) })
	}
	if !batch.HasMore {
		state = indexState{Pass: state.Pass, Complete: true}
	}
	batch.NextCursor, err = indexfeed.EncodeCursor(scope, projection, state)
	return batch, err
}
