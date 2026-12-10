package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type testDeleter func(context.Context, string) error

func (testDeleter) Source() entity.SessionSource { return entity.SessionSourceCodex }
func (f testDeleter) DeleteSession(ctx context.Context, id string) error {
	return f(ctx, id)
}

func TestDeleteRequiresConfirmationAndRefreshesAfterSuccess(t *testing.T) {
	target, child, next := row("target-session"), row("child-session"), row("next-session")
	child.ParentRef, child.IsSubagent = target.Ref, true
	m := testModel(t, transcript(target, "user", "Target body"), transcript(child, "user", "Child body"), transcript(next, "user", "Next body"))
	loadInitialSession(t, m)
	stale := m.loadSessions()()

	deleted := 0
	m.getter = getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		if deleted == 0 {
			return []entity.SessionMetadata{target, child, next}, nil
		}
		return []entity.SessionMetadata{next}, nil
	})
	m.deletion.useCase = deleteUseCase(t, testDeleter(func(_ context.Context, id string) error {
		if id != target.Ref.ID {
			t.Fatalf("delete targeted %q, want %q", id, target.Ref.ID)
		}
		deleted++
		return nil
	}))

	enterCommand(m, "delete")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, target.Title) ||
		!strings.Contains(view, "subagents") || !strings.Contains(view, "Delete (Enter)") ||
		!strings.Contains(view, "Esc back") || strings.Contains(view, "Cancel") {
		t.Fatalf("confirmation must show the target, scope, and only the Delete action: %q", view)
	}
	pressDeleteKey(m, tea.KeyEscape)
	if view := ansi.Strip(m.View().Content); deleted != 0 || !strings.Contains(view, "Target body") || strings.Contains(view, "Delete session") {
		t.Fatalf("Esc must close confirmation without deleting: %q", view)
	}

	enterCommand(m, "delete")
	request := pressDeleteKey(m, tea.KeyEnter)
	if request == nil || deleted != 0 || !strings.Contains(ansi.Strip(m.View().Content), "Target body") {
		t.Fatal("confirmation must schedule deletion without removing the row prematurely")
	}
	if pressDeleteKey(m, tea.KeyEnter) != nil {
		t.Fatal("a second Enter must not schedule another request")
	}
	_, refresh := m.Update(request())
	if refresh == nil || deleted != 1 {
		t.Fatal("successful deletion must reload the catalog exactly once")
	}
	m.Update(stale)
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "Target body") || strings.Contains(view, target.Title) {
		t.Fatalf("old poll or preview brought back a confirmed deletion: %q", view)
	}
	if batch, ok := refresh().(tea.BatchMsg); ok {
		for _, cmd := range batch {
			msg := cmd()
			_, nextPreview := m.Update(msg)
			if _, catalog := msg.(sessionsLoaded); catalog && nextPreview != nil {
				deliver(t, m, nextPreview)
			}
		}
	} else {
		t.Fatal("expected a catalog and preview refresh")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Next body") || strings.Contains(view, "Delete session") {
		t.Fatalf("expected the next session after refreshing, got %q", view)
	}
}

func TestDeleteDoesNotRetargetOrHideOnFailure(t *testing.T) {
	first, next := row("first"), row("next")
	m := testModel(t, transcript(first, "user", "First body"), transcript(next, "user", "Next body"))
	loadInitialSession(t, m)
	requests := 0
	m.deletion.useCase = deleteUseCase(t, testDeleter(func(context.Context, string) error {
		requests++
		return errors.New("session is still active")
	}))
	enterCommand(m, "delete")
	m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{next}})
	if cmd := pressDeleteKey(m, tea.KeyEnter); cmd != nil || requests != 0 {
		t.Fatal("the open confirmation must not delete a replacement selection")
	}
	pressDeleteKey(m, tea.KeyEscape)
	enterCommand(m, "delete")
	request := pressDeleteKey(m, tea.KeyEnter)
	if request == nil {
		t.Fatal("no delete request for the newly selected session")
	}
	m.Update(request())
	if view := ansi.Strip(m.View().Content); requests != 1 || !strings.Contains(view, next.Title) ||
		!strings.Contains(view, "session is still active") {
		t.Fatalf("failed deletion must keep the session visible with its error: %q", view)
	}
}

func deleteUseCase(t *testing.T, provider ports.SessionDeleter) usecases.DeleteSessionUseCase {
	t.Helper()
	uc, err := usecases.NewDeleteSessionUseCase([]ports.SessionDeleter{provider})
	if err != nil {
		t.Fatal(err)
	}
	return uc
}

func pressDeleteKey(m *model, code rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return cmd
}
