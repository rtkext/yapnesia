package usecases

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

var ErrSessionIndexIncomplete = errors.New("session index is still building")

type SessionIndexUseCase struct {
	store            ports.SessionIndexStore
	catalogScopes    map[entity.SessionSource][]entity.SessionIndexScope
	transcriptScopes map[entity.SessionSource][]entity.SessionIndexScope
	usageScopes      []entity.SessionIndexScope
	getter           SessionGetterUseCase
	inspector        SessionInspectorUseCase
	search           SessionSearchUseCase
	stats            TokenUsageUseCase

	mu      sync.Mutex
	streams [2][]sessionIndexStream
	pending [2][]sessionIndexStream

	streamIssues sync.Map // sessionIndexStreamKey to error; reads never wait for a source scan.
}

func NewSessionIndexUseCase(store ports.SessionIndexStore, catalog []ports.SessionCatalogIndexSource, transcripts []ports.SessionTranscriptIndexSource, usage []ports.SessionTokenUsageIndexSource, getter SessionGetterUseCase, inspector SessionInspectorUseCase, search SessionSearchUseCase, stats TokenUsageUseCase) *SessionIndexUseCase {
	u := &SessionIndexUseCase{
		store: store, getter: getter, inspector: inspector, search: search, stats: stats,
		catalogScopes:    make(map[entity.SessionSource][]entity.SessionIndexScope),
		transcriptScopes: make(map[entity.SessionSource][]entity.SessionIndexScope),
	}
	if store == nil {
		return u
	}
	for _, source := range catalog {
		scope := source.IndexScope()
		if slices.Contains(u.catalogScopes[scope.Source], scope) {
			continue
		}
		u.catalogScopes[scope.Source] = append(u.catalogScopes[scope.Source], scope)
		u.streams[0] = append(u.streams[0], newSessionIndexStream(store, scope, entity.SessionIndexCatalog, source.ReadCatalogBatch, store.ApplyCatalogBatch))
	}
	for _, source := range usage {
		scope := source.IndexScope()
		if slices.Contains(u.usageScopes, scope) {
			continue
		}
		u.usageScopes = append(u.usageScopes, scope)
		u.streams[0] = append(u.streams[0], newSessionIndexStream(store, scope, entity.SessionIndexTokenUsage, source.ReadTokenUsageBatch, store.ApplyTokenUsageBatch))
	}
	for _, source := range transcripts {
		scope := source.IndexScope()
		if slices.Contains(u.transcriptScopes[scope.Source], scope) {
			continue
		}
		u.transcriptScopes[scope.Source] = append(u.transcriptScopes[scope.Source], scope)
		u.streams[1] = append(u.streams[1], newSessionIndexStream(store, scope, entity.SessionIndexTranscript, source.ReadTranscriptBatch, store.ApplyTranscriptBatch))
		if text, ok := store.(ports.SessionTextSearchIndex); ok {
			u.streams[1] = append(u.streams[1], newTranscriptSearchBackfill(text, scope))
		}
		if episodes, ok := store.(ports.EpisodeSearchRepository); ok {
			u.streams[1] = append(u.streams[1], newEpisodeBackfill(episodes, scope))
		}
	}
	for _, streams := range u.streams {
		slices.SortFunc(streams, func(a, b sessionIndexStream) int {
			return cmp.Or(cmp.Compare(a.projection, b.projection), compareIndexScopes(a.scope, b.scope))
		})
	}
	slices.SortFunc(u.usageScopes, compareIndexScopes)
	return u
}

func compareIndexScopes(a, b entity.SessionIndexScope) int {
	return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.StoreID, b.StoreID))
}

func (u *SessionIndexUseCase) Catalog(ctx context.Context, sources []entity.SessionSource, limit int) ([]entity.SessionMetadata, error) {
	var scopes []entity.SessionIndexScope
	seen := make(map[entity.SessionSource]bool, len(sources))
	for _, source := range sources {
		if !seen[source] {
			scopes = append(scopes, u.catalogScopes[source]...)
			seen[source] = true
		}
	}

	var rows []entity.SessionMetadata
	var indexErr, err error
	if len(scopes) != 0 {
		var indexed []entity.IndexedSession
		indexed, indexErr = u.store.ListCatalog(ctx, scopes, limit)
		if indexErr == nil {
			rows = make([]entity.SessionMetadata, 0, len(indexed))
			for _, row := range indexed {
				rows = append(rows, row.Metadata)
			}
		}
	}
	indexedCount := len(rows)
	for _, source := range sources {
		if !seen[source] || (indexErr == nil && len(u.catalogScopes[source]) != 0) {
			continue
		}
		delete(seen, source)
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
			break
		}
		if u.getter == nil {
			err = errors.Join(err, fmt.Errorf("%w: %q", ErrUnsupportedSessionSource, source))
			continue
		}
		raw, rawErr := u.getter.Execute(ctx, source)
		rows = append(rows, raw...)
		err = errors.Join(err, rawErr)
	}
	if len(rows) != indexedCount {
		slices.SortStableFunc(rows, func(a, b entity.SessionMetadata) int {
			return cmp.Or(indexCatalogActivity(b).Compare(indexCatalogActivity(a)), cmp.Compare(a.Ref.Source, b.Ref.Source), cmp.Compare(a.Ref.ID, b.Ref.ID))
		})
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	if indexErr == nil {
		for _, scope := range scopes {
			err = errors.Join(err, u.streamIssue(scope, entity.SessionIndexCatalog))
		}
	} else if err != nil {
		err = errors.Join(indexErr, err)
	}
	return rows, err
}

func indexCatalogActivity(row entity.SessionMetadata) time.Time {
	if row.ModifiedAt.IsZero() {
		return row.StartedAt
	}
	return row.ModifiedAt
}

func (u *SessionIndexUseCase) Inspect(ctx context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
	for _, scope := range u.transcriptScopes[ref.Source] {
		if inspection, err := u.store.ReadInspection(ctx, scope, ref); err == nil && inspection != nil {
			return *inspection, nil
		}
	}
	if inspector, ok := u.inspector.(interface {
		ExecuteLocated(context.Context, entity.SessionRef, string) (entity.SessionInspection, error)
	}); ok {
		for _, scope := range u.catalogScopes[ref.Source] {
			row, err := u.store.ReadCatalogSession(ctx, scope, ref)
			if err == nil && row != nil && row.Locator != "" {
				return inspector.ExecuteLocated(ctx, ref, row.Locator)
			}
		}
	}
	return u.inspector.Execute(ctx, ref)
}

func (u *SessionIndexUseCase) Search(ctx context.Context, pattern SearchPattern, refs []entity.SessionRef) (map[entity.SessionRef]bool, error) {
	if u.store == nil || pattern.expression == nil {
		return u.search.Execute(ctx, pattern, refs)
	}
	bySource := make(map[entity.SessionSource][]string)
	for _, ref := range refs {
		bySource[ref.Source] = append(bySource[ref.Source], ref.ID)
	}
	hits := make(map[entity.SessionRef]bool)
	covered := make(map[entity.SessionRef]bool)
	match := func(entry entity.SessionEntry) bool {
		text, visible := transcript.MessageText(entry)
		return visible && pattern.Match(text)
	}
	text, optimize := u.store.(ports.SessionTextSearchIndex)
	for source, ids := range bySource {
		for _, scope := range u.transcriptScopes[source] {
			var matches, known []string
			if optimize && pattern.literal != "" {
				matches, known, _ = text.MatchIndexedTranscriptsWithLiteral(ctx, scope, ids, pattern.literal, match)
			} else {
				matches, known, _ = u.store.MatchIndexedTranscripts(ctx, scope, ids, match)
			}
			for _, id := range matches {
				hits[entity.SessionRef{Source: source, ID: id}] = true
			}
			for _, id := range known {
				covered[entity.SessionRef{Source: source, ID: id}] = true
			}
		}
	}
	var misses []entity.SessionRef
	for _, ref := range refs {
		if !covered[ref] {
			misses = append(misses, ref)
		}
	}
	raw, err := u.search.Execute(ctx, pattern, misses)
	for ref := range raw {
		hits[ref] = true
	}
	return hits, err
}

func (u *SessionIndexUseCase) Stats(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	if len(u.usageScopes) == 0 {
		return u.stats.Load(ctx, since, until)
	}

	// Check readiness before querying rows so a concurrent commit can't make an
	// older snapshot look complete.
	var issues error
	for _, scope := range u.usageScopes {
		progress, err := u.store.Progress(ctx, scope, entity.SessionIndexTokenUsage)
		switch {
		case err != nil:
			issues = errors.Join(issues, fmt.Errorf("%s: %w", scope.Source, err))
		case !progress.Complete:
			issues = errors.Join(issues, fmt.Errorf("%s: %w", scope.Source, ErrSessionIndexIncomplete))
		}
		issues = errors.Join(issues, u.streamIssue(scope, entity.SessionIndexTokenUsage))
	}
	totals, indexErr := u.store.ReadIndexedUsage(ctx, u.usageScopes, since, until)
	if indexErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rows, err := u.stats.Load(ctx, since, until)
		for _, scope := range u.usageScopes {
			if !slices.ContainsFunc(u.stats.repositories, func(r ports.TokenUsageRepository) bool { return r.Source() == scope.Source }) {
				return rows, errors.Join(err, indexErr)
			}
		}
		if err != nil {
			err = errors.Join(err, indexErr)
		}
		return rows, err
	}
	var unindexed []ports.TokenUsageRepository
	for _, r := range u.stats.repositories {
		if !slices.ContainsFunc(u.usageScopes, func(scope entity.SessionIndexScope) bool { return scope.Source == r.Source() }) {
			unindexed = append(unindexed, r)
		}
	}
	if totals == nil {
		totals = make(entity.TokenUsageTotals)
	}
	raw, rawErr := (TokenUsageUseCase{repositories: unindexed}).Load(ctx, since, until)
	totals.Merge(raw)
	return totals, errors.Join(issues, rawErr)
}
