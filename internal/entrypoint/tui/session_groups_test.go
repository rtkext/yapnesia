package tui

import (
	"strings"
	"testing"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSessionGroupsFoldWithSpaceAndKeepSelectionOnRefresh(t *testing.T) {
	parent, child, grandchild, orphan := row("primary"), row("worker"), row("review"), row("unattached")
	child.IsSubagent, child.ParentRef = true, parent.Ref
	grandchild.IsSubagent, grandchild.ParentRef = true, child.Ref
	orphan.IsSubagent, orphan.ParentRef = true, row("missing").Ref
	m := testModel(t, transcript(grandchild, "assistant", "Review transcript"), transcript(child, "assistant", "Worker transcript"),
		transcript(parent, "assistant", "Primary transcript"), transcript(orphan, "assistant", "Unattached transcript"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	view := func() string { return ansi.Strip(m.View().Content) }
	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	if got := view(); !strings.Contains(got, "▸ primary (1)") || strings.Contains(got, "[s] worker") ||
		!strings.Contains(got, "[s] unattached") || !strings.Contains(got, "Primary transcript") {
		t.Fatalf("want collapsed group and visible orphan: %q", got)
	}

	if _, cmd := m.Update(space); cmd != nil {
		t.Fatal("expanding the selected group should not reload its transcript")
	}
	if got := view(); !strings.Contains(got, "▾ primary (1)") || !strings.Contains(got, "  ▸ [s] worker (1)") || strings.Contains(got, "[s] review") {
		t.Fatalf("want the child but not the still-folded grandchild: %q", got)
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	deliver(t, m, cmd)
	m.Update(space)
	if got := view(); !strings.Contains(got, "    [s] review") || !strings.Contains(got, "Worker transcript") {
		t.Fatalf("want both nested levels and the worker's preview: %q", got)
	}

	_, cmd = m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{orphan, grandchild, child, parent}})
	if got := view(); cmd != nil || !strings.Contains(got, "3/4") ||
		!strings.Contains(got, "▾ primary (1)") || !strings.Contains(got, "▾ [s] worker (1)") || !strings.Contains(got, "Worker transcript") {
		t.Fatalf("refresh lost folding or selection: %q", got)
	}

	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	deliver(t, m, cmd)
	m.Update(space)
	if got := view(); strings.Contains(got, "[s] worker") || strings.Contains(got, "[s] review") || !strings.Contains(got, "2/2") {
		t.Fatalf("collapsing the root should hide the full subtree: %q", got)
	}
}

func TestInvalidSessionGroupLinksLeaveRowsVisible(t *testing.T) {
	a, b, same := row("cycle-a"), row("cycle-b"), row("self-link")
	a.ParentRef, b.ParentRef, same.ParentRef = b.Ref, a.Ref, same.Ref
	m := testModel(t, transcript(a, "assistant", "A transcript"), transcript(b, "assistant", "B transcript"),
		transcript(same, "assistant", "Independent transcript"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 16})
	loadInitialSession(t, m)
	got := ansi.Strip(m.View().Content)
	if !strings.Contains(got, "1/3") || strings.ContainsAny(got, "▸▾") {
		t.Fatalf("cycles and self-links should not create groups or suppress rows: %q", got)
	}
}
