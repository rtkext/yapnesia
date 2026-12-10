package kimi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/indexfeed"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type journalCursor struct {
	Page     uint64
	Offset   int64  // Exclusive end of the next native index row.
	Agent    string // Last examined agent directory in that row, if not yet finished.
	Size     int64  // Snapshot extent; appends become visible in the next pass.
	Modified int64
	Anchor   [32]byte
	Done     bool
	// shortcut: keep exact IDs until index storage can track membership for a pass.
	Seen map[string]struct{} `json:",omitempty"`
}

func (r *SessionRepository) IndexScope() entity.SessionIndexScope {
	return indexfeed.Scope(r.Source(), r.home)
}

func (r *SessionRepository) ReadCatalogBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	return readIndexBatch(ctx, r, cursor, entity.SessionIndexCatalog, limit, func(root *os.Root, s catalogSession) (entity.IndexedSession, bool, error) {
		state := stateAt(ctx, root, s.row.Dir)
		if s.agent != "main" {
			if _, _, visible := (catalogSession{s.row, "main"}).catalogMetadata(ctx, root, state); !visible {
				return entity.IndexedSession{}, false, nil
			}
		}
		meta, info, visible := s.catalogMetadata(ctx, root, state)
		if !visible {
			return entity.IndexedSession{}, false, nil
		}
		metadata := fmt.Sprintf("%q %q %d %d", meta.Title, meta.CWD, meta.StartedAt.UnixMilli(), meta.ModifiedAt.UnixMilli())
		rev := fmt.Sprintf("%s:%x", revision(s.wire(), info), sha256.Sum256([]byte(metadata)))
		return entity.IndexedSession{Metadata: meta, Locator: s.wire(), Revision: rev}, true, nil
	})
}

func (r *SessionRepository) ReadTranscriptBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTranscript], error) {
	return readIndexBatch(ctx, r, cursor, entity.SessionIndexTranscript, limit, func(root *os.Root, s catalogSession) (entity.IndexedTranscript, bool, error) {
		snapshot := entity.IndexedTranscript{Ref: s.ref()}
		info, err := readWire(ctx, root, s.wire(), func(entry entity.SessionEntry) bool {
			snapshot.Entries = append(snapshot.Entries, entry)
			return true
		})
		if err != nil {
			return snapshot, false, err
		}
		snapshot.Revision = revision(s.wire(), info)
		return snapshot, true, nil
	})
}

func (r *SessionRepository) ReadTokenUsageBatch(ctx context.Context, cursor entity.SessionIndexCursor, limit int) (entity.SessionIndexBatch[entity.IndexedTokenUsage], error) {
	return readIndexBatch(ctx, r, cursor, entity.SessionIndexTokenUsage, limit, func(root *os.Root, s catalogSession) (entity.IndexedTokenUsage, bool, error) {
		snapshot := entity.IndexedTokenUsage{Ref: s.ref()}
		info, err := readWireTokenEvents(ctx, root, s, func(event entity.TokenUsageEvent) {
			snapshot.Events = append(snapshot.Events, event)
		})
		if err != nil {
			return snapshot, false, err
		}
		snapshot.Revision = fmt.Sprintf("%s:%x", revision(s.wire(), info), sha256.Sum256([]byte(s.row.WorkDir)))
		return snapshot, true, nil
	})
}

// Anchor a small window around the next row without re-reading the consumed suffix.
// Rows rewritten outside this window are picked up in the next pass.
func journalAnchor(f *os.File, offset, size int64) ([32]byte, error) {
	start, end := max(0, offset-64), offset+min(64, size-offset)
	var buf [128]byte
	if _, err := f.ReadAt(buf[:end-start], start); err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(buf[:end-start]), nil
}

func previousJournalRow(ctx context.Context, file *os.File, end int64, buf []byte) ([]byte, int64, error) {
	for scanEnd := end; scanEnd > 0; {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		start := max(0, scanEnd-int64(len(buf)))
		block := buf[:scanEnd-start]
		if _, err := file.ReadAt(block, start); err != nil {
			return nil, 0, err
		}
		search := block
		if scanEnd == end && block[len(block)-1] == '\n' {
			search = block[:len(block)-1]
		}
		i := bytes.LastIndexByte(search, '\n') + 1
		if i > 0 || start == 0 {
			start += int64(i)
			if end-start > smallFileLimit {
				break
			}
			if scanEnd == end {
				return block[i:], start, nil
			}
			line := make([]byte, end-start)
			_, err := file.ReadAt(line, start)
			return line, start, err
		}
		if end-start > smallFileLimit {
			break
		}
		scanEnd = start
	}
	return nil, 0, errors.New("Kimi index row exceeds 1 MiB")
}

func readIndexBatch[T any](ctx context.Context, r *SessionRepository, cursor entity.SessionIndexCursor, stream entity.SessionIndexProjection, limit int, project func(*os.Root, catalogSession) (T, bool, error)) (entity.SessionIndexBatch[T], error) {
	batch := entity.SessionIndexBatch[T]{NextCursor: cursor}
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	if limit <= 0 {
		return batch, errors.New("Kimi index batch limit must be positive")
	}
	scope := r.IndexScope()
	pos, err := indexfeed.DecodeCursor[journalCursor](cursor, scope, stream)
	if err != nil {
		return batch, err
	}
	if cursor != "" && (pos.Page == 0 || pos.Offset < 0 || pos.Offset > pos.Size) {
		return batch, errors.New("invalid Kimi index checkpoint")
	}

	missing := func() (entity.SessionIndexBatch[T], error) {
		if pos.Page == 0 || pos.Done {
			return batch, nil
		}
		pos.Done, pos.Seen = true, nil
		next, err := indexfeed.EncodeCursor(scope, stream, pos)
		batch.NextCursor = next
		return batch, err
	}
	root, err := os.OpenRoot(r.home)
	if errors.Is(err, fs.ErrNotExist) {
		return missing()
	}
	if err != nil {
		return batch, err
	}
	defer root.Close()
	file, info, err := sessionfiles.OpenRegular(root, indexJournal)
	if errors.Is(err, fs.ErrNotExist) {
		return missing()
	}
	if err != nil {
		return batch, err
	}
	defer file.Close()

	size, modified := info.Size(), info.ModTime().UnixNano()
	restart := pos.Page == 0 || pos.Done || size < pos.Size || (size == pos.Size && modified != pos.Modified)
	if pos.Page != 0 && !restart {
		anchor, err := journalAnchor(file, pos.Offset, pos.Size)
		if err != nil {
			return batch, err
		}
		restart = anchor != pos.Anchor
	}
	if restart {
		pos.Offset, pos.Agent, pos.Seen = size, "", nil
		pos.Size, pos.Modified = size, modified
	}
	if pos.Seen == nil {
		pos.Seen = make(map[string]struct{})
	}
	var block [4096]byte
	for limit > 0 && pos.Offset > 0 {
		line, next, err := previousJournalRow(ctx, file, pos.Offset, block[:])
		if err != nil {
			return batch, fmt.Errorf("Kimi index row ending at %d: %w", pos.Offset, err)
		}
		row, valid := decodeIndexRow(r.home, line)
		_, seen := pos.Seen[row.ID]
		if !valid || (pos.Agent == "" && seen) {
			pos.Offset, pos.Agent = next, ""
			limit--
			continue
		}
		// The newest valid index row owns all of the parent's agents, even
		// when the referenced directory or a wire no longer exists.
		pos.Seen[row.ID] = struct{}{}

		// shortcut: sort names in one parent's agent directory; add native directory paging if fan-out grows large.
		agents, err := fs.ReadDir(root.FS(), row.Dir+"/agents")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return batch, err
		}
		i := sort.Search(len(agents), func(i int) bool { return agents[i].Name() > pos.Agent })
		if i == len(agents) {
			limit--
		}
		for ; i < len(agents) && limit > 0; i++ {
			if err := ctx.Err(); err != nil {
				return batch, err
			}
			agent := agents[i]
			pos.Agent = agent.Name()
			limit--
			if !agent.IsDir() || !validAgent(pos.Agent) {
				continue
			}
			s := catalogSession{row, pos.Agent}
			entry, err := root.Lstat(s.wire())
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return batch, err
			}
			if !entry.Mode().IsRegular() {
				continue
			}
			value, emit, err := project(root, s)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return batch, err
			}
			if emit {
				batch.Upserts = append(batch.Upserts, value)
			}
		}
		if i == len(agents) {
			pos.Offset, pos.Agent = next, ""
		}
	}
	if err := ctx.Err(); err != nil {
		return batch, err
	}
	pos.Page++
	pos.Done = pos.Offset == 0
	if pos.Done {
		pos.Seen = nil
	} else {
		pos.Anchor, err = journalAnchor(file, pos.Offset, pos.Size)
		if err != nil {
			return batch, err
		}
	}
	batch.HasMore = !pos.Done
	batch.NextCursor, err = indexfeed.EncodeCursor(scope, stream, pos)
	return batch, err
}
