package usecases

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

var errEpisodeSearchUnavailable = errors.New("episode search index is unavailable")

func (u *SessionIndexUseCase) SearchEpisodes(ctx context.Context, query string, limit int) (entity.EpisodeSearchResult, error) {
	var out entity.EpisodeSearchResult
	repo, ok := u.store.(ports.EpisodeSearchRepository)
	if !ok {
		return out, errEpisodeSearchUnavailable
	}
	query = strings.TrimSpace(query)
	if len(query) == 0 || len(query) > 4096 {
		return out, errors.New("episode search requires a query of 1–4096 bytes")
	}
	limit = min(max(1, limit), 32)
	var scopes []entity.SessionIndexScope
	for _, registered := range u.transcriptScopes {
		scopes = append(scopes, registered...)
	}
	if len(scopes) == 0 {
		return out, errEpisodeSearchUnavailable
	}
	slices.SortFunc(scopes, compareIndexScopes)
	for _, scope := range scopes {
		progress, err := u.store.Progress(ctx, scope, entity.SessionIndexTranscript)
		if err != nil || !progress.Complete || u.streamIssue(scope, entity.SessionIndexTranscript) != nil {
			out.ProvidersSyncing = true
		}
	}
	lists, err := repo.EpisodeCandidates(ctx, scopes, query, limit*4)
	if err != nil {
		return out, err
	}
	out.Pending = lists.Pending
	for _, hit := range fuseEpisodeCandidates(lists) {
		if len(out.Hits) == limit {
			break
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		text, evidenceErr := repo.ReadEpisodeEvidence(ctx, hit.Anchor)
		if errors.Is(evidenceErr, ports.ErrEpisodeEvidenceStale) {
			out.Pending = true
			continue
		}
		if evidenceErr != nil {
			err = errors.Join(err, evidenceErr)
			continue
		}
		hit.Snippet = text
		out.Hits = append(out.Hits, hit)
	}
	return out, err
}

func (u *SessionIndexUseCase) OpenEpisode(ctx context.Context, anchor entity.EpisodeAnchor) (entity.SessionInspection, error) {
	var empty entity.SessionInspection
	if !slices.Contains(u.transcriptScopes[anchor.Scope.Source], anchor.Scope) {
		return empty, ports.ErrEpisodeEvidenceStale
	}
	ref := entity.SessionRef{Source: anchor.Scope.Source, ID: anchor.SessionID}
	row, err := u.store.ReadInspection(ctx, anchor.Scope, ref)
	if err != nil {
		return empty, err
	}
	i := anchor.Span.Entry
	if row == nil || row.Revision != anchor.Revision || row.Metadata.Ref != ref || i < 0 || i >= len(row.Entries) {
		return empty, ports.ErrEpisodeEvidenceStale
	}
	if _, ok := transcript.EpisodeSpanText(row.Entries[i], anchor.Span); !ok {
		return empty, ports.ErrEpisodeEvidenceStale
	}
	return *row, nil
}

func fuseEpisodeCandidates(lists entity.EpisodeCandidateLists) []entity.EpisodeHit {
	type episodeKey struct {
		scope   entity.SessionIndexScope
		id, rev string
		episode int
	}
	type ranked struct {
		entity.EpisodeHit
		score float64
	}
	byKey := make(map[episodeKey]int)
	var rows []ranked
	// Prefer the exact structural evidence when both channels found the episode.
	for _, channel := range [][]entity.EpisodeHit{lists.Structural, lists.Lexical} {
		seen := make(map[episodeKey]bool, len(channel))
		for _, candidate := range channel {
			a := candidate.Anchor
			key := episodeKey{a.Scope, a.SessionID, a.Revision, a.Episode}
			if seen[key] {
				continue
			}
			seen[key] = true
			score := 1 / float64(60+len(seen))
			if index, exists := byKey[key]; exists {
				row := &rows[index]
				row.score += score
				current := row.Anchor.Span
				next := a.Span
				same := current == next
				overlap := current.Entry == next.Entry && current.Start < next.End && next.Start < current.End
				if !same && !overlap {
					row.OtherEvidence = append(row.OtherEvidence, a)
				}
			} else {
				byKey[key] = len(rows)
				rows = append(rows, ranked{candidate, score})
			}
		}
	}
	slices.SortFunc(rows, func(a, b ranked) int {
		x, y := a.Anchor, b.Anchor
		return cmp.Or(cmp.Compare(b.score, a.score), compareIndexScopes(x.Scope, y.Scope),
			cmp.Compare(x.SessionID, y.SessionID), cmp.Compare(x.Revision, y.Revision), cmp.Compare(x.Episode, y.Episode))
	})
	out := make([]entity.EpisodeHit, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.EpisodeHit)
	}
	return out
}
