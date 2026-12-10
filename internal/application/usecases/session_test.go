package usecases_test

import (
	"context"
	"errors"
	"testing"
	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
)

type history struct {
	source entity.SessionSource
	text   string
}

func (h history) Source() entity.SessionSource { return h.source }

func (h history) List(context.Context) ([]entity.SessionMetadata, error) {
	return []entity.SessionMetadata{{Ref: entity.SessionRef{Source: h.source, ID: "same"}}}, nil
}

func (h history) Get(_ context.Context, id string) (entity.SessionInspection, error) {
	if id != "same" {
		return entity.SessionInspection{}, ports.ErrSessionNotFound
	}
	return entity.SessionInspection{
		Metadata: entity.SessionMetadata{Ref: entity.SessionRef{Source: h.source, ID: id}},
		Entries:  []entity.SessionEntry{{Text: h.text}},
	}, nil
}

func (h history) Refresh(ctx context.Context, id, _ string) (*entity.SessionInspection, error) {
	inspection, err := h.Get(ctx, id)
	return &inspection, err
}

func TestSessionUseCasesRouteBySource(t *testing.T) {
	ctx := t.Context()
	repos := []ports.SessionRepository{
		history{source: entity.SessionSourceCodex, text: "Codex log"},
		history{source: "other", text: "other log"},
	}

	getter, err := usecases.NewSessionGetterUseCase(repos)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := getter.Execute(ctx, entity.SessionSourceCodex)
	if err != nil || len(rows) != 1 || rows[0].Ref.Source != entity.SessionSourceCodex {
		t.Fatalf("list = %+v, %v", rows, err)
	}

	inspector, err := usecases.NewSessionInspectorUseCase(repos)
	if err != nil {
		t.Fatal(err)
	}
	ref := entity.SessionRef{Source: "other", ID: "same"}
	detail, err := inspector.Execute(ctx, ref)
	if err != nil || detail.Metadata.Ref != ref || len(detail.Entries) != 1 || detail.Entries[0].Text != "other log" {
		t.Fatalf("inspection = %+v, %v", detail, err)
	}

	if _, err := getter.Execute(ctx, ""); !errors.Is(err, usecases.ErrUnsupportedSessionSource) {
		t.Fatalf("list with unset source: %v", err)
	}
	if _, err := inspector.Execute(ctx, entity.SessionRef{Source: "unregistered", ID: "same"}); !errors.Is(err, usecases.ErrUnsupportedSessionSource) {
		t.Fatalf("inspect with unregistered source: %v", err)
	}
}

func TestSessionUseCasesRejectDuplicateSource(t *testing.T) {
	repos := []ports.SessionRepository{
		history{source: entity.SessionSourceCodex},
		history{source: entity.SessionSourceCodex},
	}
	if _, err := usecases.NewSessionGetterUseCase(repos); err == nil {
		t.Fatal("getter accepted duplicate Codex adapters")
	}
	if _, err := usecases.NewSessionInspectorUseCase(repos); err == nil {
		t.Fatal("inspector accepted duplicate Codex adapters")
	}
}
