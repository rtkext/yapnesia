package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func (r *SessionRepository) MatchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	root, err := r.openHome(ctx)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, ports.ErrSessionNotFound
	}
	defer root.Close()
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	files := make(map[string]catalogEntry, len(wanted))
	var mu sync.Mutex
	// Legacy filenames need not contain the ID, so validate headers but keep only requested entries.
	_, discoveryErr := sessionfiles.ScanAvailable(ctx, root, []string{"sessions", "archived_sessions"}, isRollout, func(ctx context.Context, path string) (struct{}, error) {
		entry, err := readCatalogEntry(ctx, root, path, nil)
		if err != nil {
			// A missing requested ID will be counted below; an unrelated bad header must not abort the search.
			return struct{}{}, ctx.Err()
		}
		id := entry.metadata.Ref.ID
		if _, ok := wanted[id]; ok && id != "" {
			mu.Lock()
			if current, found := files[id]; !found || entry.preferredTo(current) {
				files[id] = entry
			}
			mu.Unlock()
		}
		return struct{}{}, nil
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var hits []string
	var firstError error
	unavailable := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return hits, err
		}
		file, ok := files[id]
		if !ok {
			err = fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
		} else {
			var matched bool
			matched, err = matchTranscript(ctx, root, file.path, id, match)
			if matched {
				hits = append(hits, id)
			}
		}
		if err != nil {
			unavailable++
			if firstError == nil {
				firstError = err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return hits, err
	}
	if unavailable != 0 {
		return hits, errors.Join(discoveryErr, fmt.Errorf("%d transcripts unavailable: %w", unavailable, firstError))
	}
	return hits, discoveryErr
}

func matchTranscript(ctx context.Context, root *os.Root, path, id string, match func(entity.SessionEntry) bool) (bool, error) {
	header, matched := false, false
	_, err := sessionfiles.ReadLines(ctx, root, path, func(line []byte, terminated bool) (bool, error) {
		record, ok, err := decodeRecord(line, terminated)
		if err != nil || !ok {
			return true, err
		}
		if !header {
			metadata, err := record.metadata()
			if err != nil {
				return false, err
			}
			if metadata.Ref.ID != id {
				return false, fmt.Errorf("session changed: expected ID %q, got %q", id, metadata.Ref.ID)
			}
			header = true
			return true, nil
		}
		if record.Type == "response_item" {
			entry, ok, err := record.entry()
			if err != nil {
				return false, err
			}
			matched = ok && match(entry)
		}
		return !matched, nil
	})
	if err == nil && !header {
		err = fmt.Errorf("%w: %q", ports.ErrSessionNotFound, id)
	}
	return matched, err
}
