package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"ass/internal/application/ports"
	"ass/internal/domain/entity"
	"ass/internal/infrastructure/sessionfiles"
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
	entries, discoveryErr := sessionfiles.ScanAvailable(ctx, root, []string{"sessions", "archived_sessions"}, isRollout, func(ctx context.Context, path string) (catalogEntry, error) {
		entry, err := readCatalogEntry(ctx, root, path, nil)
		if err != nil {
			// A missing requested ID will be counted below; an unrelated bad header must not abort the search.
			return catalogEntry{}, ctx.Err()
		}
		return entry, nil
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files := preferredCatalog(entries)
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
			if ok && entry.Kind == entity.SessionEntryMessage {
				switch entry.Role {
				case "system", "developer":
					return true, nil
				case "user":
					entry.Text, ok = searchableUserText(line, entry.Text)
				}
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

func searchableUserText(line []byte, original string) (string, bool) {
	var record activityRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return original, true
	}
	kinds, valid := record.contentKinds()
	if !valid {
		return original, true
	}
	if len(kinds) == 0 {
		return original, !record.housekeepingUser(nil)
	}
	parts := record.typedParts(kinds)
	return strings.Join(parts, "\n"), len(parts) != 0
}
