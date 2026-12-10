package sessionindex_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionindex"
)

type relatedCatalogScope struct{ scope entity.SessionIndexScope }

func (s relatedCatalogScope) IndexScope() entity.SessionIndexScope { return s.scope }

func (relatedCatalogScope) ReadCatalogBatch(context.Context, entity.SessionIndexCursor, int) (entity.SessionIndexBatch[entity.IndexedSession], error) {
	return entity.SessionIndexBatch[entity.IndexedSession]{}, errors.New("related reads must not scan provider history")
}

func relatedUseCase(r *sessionindex.Repository, scopes ...entity.SessionIndexScope) *usecases.SessionIndexUseCase {
	sources := make([]ports.SessionCatalogIndexSource, 0, len(scopes))
	for _, scope := range scopes {
		sources = append(sources, relatedCatalogScope{scope})
	}
	return usecases.NewSessionIndexUseCase(r, sources, nil, nil, nil, nil, usecases.SessionSearchUseCase{}, usecases.TokenUsageUseCase{})
}

func TestRelatedUsesScopedExplicitEdgesBeforeRecentProjectNeighbors(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	kimi := entity.SessionIndexScope{Source: entity.SessionSourceKimi, StoreID: "kimi"}
	stale := entity.SessionIndexScope{Source: primary.Source, StoreID: "unconfigured"}
	add := func(scope entity.SessionIndexScope, rows ...entity.IndexedSession) {
		t.Helper()
		for i := range rows {
			rows[i].Metadata.Ref.Source = scope.Source
		}
		must(t, r.ApplyCatalogBatch(ctx, scope, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{Upserts: rows}))
	}
	newRow := func(id, cwd string, activity time.Time, parent entity.SessionRef) entity.IndexedSession {
		row := catalog(id, "r1", activity, time.Time{})
		row.Metadata.CWD = cwd
		row.Metadata.ParentRef = parent
		return row
	}
	add(primary,
		newRow("selected", "/project", at, ref("parent")),
		newRow("parent", "/project", at.Add(-time.Hour), ref("selected")),
		newRow("child-b", "/elsewhere", at, ref("selected")),
		newRow("child-a", "/project", at, ref("selected")),
		newRow("leaf", "/elsewhere", at, ref("child-b")),
		newRow("peer", "/project", at, entity.SessionRef{}),
		newRow("similar", "/project-old", at.Add(time.Hour), entity.SessionRef{}),
		newRow("blank", "", at.Add(time.Hour), entity.SessionRef{}),
		newRow("other-blank", "", at, entity.SessionRef{}),
		newRow("wrong-parent-source", "/elsewhere", at, entity.SessionRef{Source: kimi.Source, ID: "selected"}),
	)
	add(archive,
		newRow("peer", "/project", at, entity.SessionRef{}),
		newRow("foreign-child", "/elsewhere", at, ref("selected")),
	)
	add(kimi, newRow("recent-project", "/project", at.Add(time.Minute), entity.SessionRef{}))
	add(stale, newRow("stale-project", "/project", at.Add(time.Hour), entity.SessionRef{}))
	index := relatedUseCase(r, kimi, primary, archive)

	type relatedKey struct {
		id    string
		scope entity.SessionIndexScope
		kind  entity.SessionRelation
	}
	want := []relatedKey{
		{"parent", primary, entity.RelatedParent},
		{"child-a", primary, entity.RelatedChild},
		{"child-b", primary, entity.RelatedChild},
		{"recent-project", kimi, entity.RelatedProject},
		{"peer", archive, entity.RelatedProject},
		{"peer", primary, entity.RelatedProject},
	}
	for _, limit := range []int{20, 4} {
		got, err := index.Related(ctx, ref("selected"), limit)
		must(t, err)
		var keys []relatedKey
		for _, row := range got {
			keys = append(keys, relatedKey{row.Metadata.Ref.ID, row.Scope, row.Relation})
			if row.Metadata.Ref.Source != row.Scope.Source || row.Metadata.Title == "" {
				t.Fatalf("unexpected metadata: %+v", row)
			}
		}
		if expected := want[:min(limit, len(want))]; !slices.Equal(keys, expected) {
			t.Fatalf("limit %d: related = %v, want %v", limit, keys, expected)
		}
	}
	got, err := index.Related(ctx, ref("blank"), 20)
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("empty working directory supplied a project relation: %+v", got)
	}
}

func TestRelatedRejectsAmbiguousSelectedRefsAndReflectsDeletion(t *testing.T) {
	ctx := context.Background()
	r := openIndex(t, indexPath(t))
	selected := catalog("selected", "r1", at, at)
	selected.Metadata.CWD = "/project"
	peer := catalog("peer", "r1", at, at)
	peer.Metadata.CWD = "/project"
	must(t, r.ApplyCatalogBatch(ctx, primary, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{selected, peer},
	}))
	must(t, r.ApplyCatalogBatch(ctx, archive, ports.SessionIndexCheckpoint{}, entity.SessionIndexBatch[entity.IndexedSession]{
		Upserts: []entity.IndexedSession{selected},
	}))
	index := relatedUseCase(r, primary, archive)
	if got, err := index.Related(ctx, ref("selected"), 10); !errors.Is(err, ports.ErrAmbiguousRelatedSession) || len(got) != 0 {
		t.Fatalf("ambiguous selected ref = (%+v, %v)", got, err)
	}
	must(t, r.ForgetSessions(ctx, archive, []entity.SessionRef{ref("selected")}))
	got, err := index.Related(ctx, ref("selected"), 10)
	must(t, err)
	if len(got) != 1 || got[0].Metadata.Ref.ID != "peer" {
		t.Fatalf("related after removing duplicate = %+v", got)
	}
	must(t, r.ForgetSessions(ctx, primary, []entity.SessionRef{ref("peer")}))
	got, err = index.Related(ctx, ref("selected"), 10)
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("related still includes deleted peer: %+v", got)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := index.Related(canceled, ref("selected"), 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled related = %v", err)
	}
}
