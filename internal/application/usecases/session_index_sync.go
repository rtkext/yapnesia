package usecases

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

const sessionIndexBatchSize = 16
const episodeSearchProjection entity.SessionIndexProjection = "transcript-search-episode"

type SessionIndexUpdate struct {
	Catalog, Transcript, Usage bool
	More                       bool
}

type sessionIndexStreamKey struct {
	scope      entity.SessionIndexScope
	projection entity.SessionIndexProjection
}

type sessionIndexStream struct {
	sessionIndexStreamKey
	run func(context.Context) (changed, more bool, err error)
}

func newSessionIndexStream[T any](
	store ports.SessionIndexStore,
	scope entity.SessionIndexScope,
	projection entity.SessionIndexProjection,
	read func(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[T], error),
	apply func(context.Context, entity.SessionIndexScope, ports.SessionIndexCheckpoint, entity.SessionIndexBatch[T]) error,
) sessionIndexStream {
	run := func(ctx context.Context) (bool, bool, error) {
		checkpoint, err := store.Checkpoint(ctx, scope, projection)
		if err != nil {
			return false, false, err
		}
		batch, err := read(ctx, checkpoint.Cursor, sessionIndexBatchSize)
		if err != nil {
			return false, false, err
		}
		changed := len(batch.Upserts)+len(batch.Removed) != 0
		if (changed || batch.HasMore) && batch.NextCursor == checkpoint.Cursor {
			return false, false, errors.New("session index source did not advance its cursor")
		}
		if !changed && !batch.HasMore {
			progress, err := store.Progress(ctx, scope, projection)
			if err != nil {
				return false, false, err
			}
			changed = !progress.Complete
			if !changed && batch.NextCursor == checkpoint.Cursor {
				return false, false, nil
			}
		}
		if err := apply(ctx, scope, checkpoint, batch); err != nil {
			return false, false, err
		}
		return changed, batch.HasMore, nil
	}
	return sessionIndexStream{sessionIndexStreamKey{scope, projection}, run}
}

func newTranscriptSearchBackfill(store ports.SessionTextSearchIndex, scope entity.SessionIndexScope) sessionIndexStream {
	var after string
	done := false
	return sessionIndexStream{sessionIndexStreamKey{scope, "transcript-search"}, func(ctx context.Context) (bool, bool, error) {
		if done {
			return false, false, nil
		}
		last, more, err := store.BackfillTranscriptSearch(ctx, scope, after, sessionIndexBatchSize)
		if err == nil {
			after, done = last, !more
		}
		return false, more, err
	}}
}

func newEpisodeBackfill(store ports.EpisodeSearchRepository, scope entity.SessionIndexScope) sessionIndexStream {
	return sessionIndexStream{sessionIndexStreamKey{scope, episodeSearchProjection}, func(ctx context.Context) (bool, bool, error) {
		more, err := store.BackfillEpisodes(ctx, scope, 4)
		return false, more, err
	}}
}

// Step reads at most one bounded provider or search-backfill batch. Failed streams resume at their
// saved cursor on the next scheduled pass rather than spinning on an error.
func (u *SessionIndexUseCase) Step(ctx context.Context) (SessionIndexUpdate, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var update SessionIndexUpdate
	if err := ctx.Err(); err != nil {
		return update, err
	}
	if len(u.pending[0])+len(u.pending[1]) == 0 {
		for i, streams := range u.streams {
			u.pending[i] = append(u.pending[i][:0], streams...)
		}
	}
	for i, pending := range u.pending {
		if len(pending) == 0 {
			continue
		}
		stream := pending[0]
		u.pending[i] = slices.Delete(pending, 0, 1)
		changed, more, err := stream.run(ctx)
		if more {
			u.pending[i] = append(u.pending[i], stream)
		}
		if errors.Is(err, ports.ErrIndexCursorConflict) {
			update.More = len(u.pending[0])+len(u.pending[1]) != 0
			return update, nil // Another process advanced or invalidated this batch.
		}
		if err != nil {
			err = fmt.Errorf("%s %s index: %w", stream.scope.Source, stream.projection, err)
		}
		switch stream.projection {
		case entity.SessionIndexCatalog:
			update.Catalog = u.updateStreamIssue(stream.sessionIndexStreamKey, more, err) || changed
		case entity.SessionIndexTranscript:
			update.Transcript = changed
			u.updateStreamIssue(stream.sessionIndexStreamKey, more, err)
			if episodes, ok := u.store.(ports.EpisodeSearchRepository); changed && ok {
				search := newEpisodeBackfill(episodes, stream.scope)
				if !slices.ContainsFunc(u.pending[1], func(s sessionIndexStream) bool { return s.sessionIndexStreamKey == search.sessionIndexStreamKey }) {
					u.pending[1] = append(u.pending[1], search)
				}
			}
		case entity.SessionIndexTokenUsage:
			update.Usage = u.updateStreamIssue(stream.sessionIndexStreamKey, more, err) || changed
		}
		update.More = len(u.pending[0])+len(u.pending[1]) != 0
		return update, err
	}
	return update, nil
}

func (u *SessionIndexUseCase) streamIssue(scope entity.SessionIndexScope, projection entity.SessionIndexProjection) error {
	issue, _ := u.streamIssues.Load(sessionIndexStreamKey{scope, projection})
	err, _ := issue.(error)
	return err
}

// Retain partial status until the failed stream finishes a successful pass.
func (u *SessionIndexUseCase) updateStreamIssue(key sessionIndexStreamKey, more bool, err error) bool {
	if err != nil {
		old, exists := u.streamIssues.Swap(key, err)
		return !exists || old.(error).Error() != err.Error()
	}
	if more {
		return false
	}
	_, hadIssue := u.streamIssues.LoadAndDelete(key)
	return hadIssue
}
