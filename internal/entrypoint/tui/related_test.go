package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRelatedSelectsCollapsedChildAndLoadsItsTranscript(t *testing.T) {
	anchor, child := row("Anchor session"), row("Child investigation")
	child.ParentRef, child.IsSubagent = anchor.Ref, true
	anchor.ModifiedAt = time.Now()
	scope := entity.SessionIndexScope{Source: child.Ref.Source, StoreID: "test-store"}
	inspection := transcript(child, "assistant", "The related result opened this transcript.")
	m := testModel(t, transcript(anchor, "user", "Original transcript"), inspection)
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 20})
	loadInitialSession(t, m)
	if view := ansi.Strip(m.View().Content); strings.Contains(view, child.Title) {
		t.Fatal("fixture must start with the child collapsed")
	}
	m.index = testSessionIndex{
		related: func(_ context.Context, ref entity.SessionRef, limit int) ([]entity.RelatedSession, error) {
			if ref != anchor.Ref || limit <= 0 {
				t.Fatalf("unexpected query %v, limit %d", ref, limit)
			}
			return []entity.RelatedSession{{Metadata: child, Scope: scope, Relation: entity.RelatedChild}}, nil
		},
		canJump: func(got entity.SessionIndexScope) bool { return got == scope },
		inspect: func(ref entity.SessionRef) (entity.SessionInspection, error) {
			if ref != child.Ref {
				t.Fatalf("unexpected inspection %v", ref)
			}
			return inspection, nil
		},
	}
	deliver(t, m, enterCommand(m, "related"))
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Related sessions") || !strings.Contains(view, "Child") || !strings.Contains(view, child.Title) {
		t.Fatalf("related session and its reason must appear in the popup: %q", view)
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil ||
		!strings.Contains(ansi.Strip(m.View().Content), "catalog is still loading") {
		t.Fatal("must not resolve an unscoped session selection against a partial catalog")
	}
	m.indexState.catalogFull = true
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 5})
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("an invisible related row must not be selectable")
	}
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 20})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	deliver(t, m, cmd)
	view = ansi.Strip(m.View().Content)
	if strings.Contains(view, "Related sessions") || !strings.Contains(view, "opened this transcript") || m.selectedItem().ref != child.Ref {
		t.Fatalf("selected child must open in the ordinary session view: %q", view)
	}
}

func TestRelatedDoesNotJumpAnUnscopedBrowserToAnOtherStore(t *testing.T) {
	first, second := row("Anchor"), row("Other profile")
	first.ModifiedAt = time.Now()
	m := testModel(t, transcript(first, "user", "Original transcript"), transcript(second, "assistant", "Other transcript"))
	loadInitialSession(t, m)
	m.indexState.catalogFull = true
	m.index = testSessionIndex{related: func(context.Context, entity.SessionRef, int) ([]entity.RelatedSession, error) {
		return []entity.RelatedSession{{
			Metadata: second, Scope: entity.SessionIndexScope{Source: second.Ref.Source, StoreID: "other-profile"},
			Relation: entity.RelatedProject,
		}}, nil
	}}
	deliver(t, m, enterCommand(m, "related"))
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || m.selectedItem().ref != first.Ref ||
		!strings.Contains(ansi.Strip(m.View().Content), "multiple stores") {
		t.Fatal("selecting a scoped result must not open another store through an unscoped reference")
	}
}

func TestClosingRelatedCancelsTheReadAndIgnoresItsResult(t *testing.T) {
	anchor := row("Anchor session")
	m := testModel(t, transcript(anchor, "user", "Background transcript"))
	loadInitialSession(t, m)
	m.index = testSessionIndex{related: func(ctx context.Context, _ entity.SessionRef, _ int) ([]entity.RelatedSession, error) {
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("closing the popup did not cancel its read: %v", ctx.Err())
		}
		return []entity.RelatedSession{{Metadata: row("Late related session"), Relation: entity.RelatedProject}}, nil
	}}
	read := enterCommand(m, "related")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	deliver(t, m, read)
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "Related sessions") || strings.Contains(view, "Late related session") {
		t.Fatalf("cancelled result changed the session view: %q", view)
	}
}
