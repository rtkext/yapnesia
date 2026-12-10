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

type scanTranscripts func(context.Context, []string, func(entity.SessionEntry) bool) ([]string, error)

func (scanTranscripts) Source() entity.SessionSource { return entity.SessionSourceCodex }

func (f scanTranscripts) MatchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	return f(ctx, ids, match)
}

func typeSearch(m *model, text string) {
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: text})
}

func assertSessionOrder(t *testing.T, m *model, want ...string) {
	t.Helper()
	view := ansi.Strip(m.View().Content)
	lines := strings.Split(view, "\n")
	for i, title := range want {
		listed, _, _ := strings.Cut(lines[i+1], "│")
		if !strings.Contains(listed, title) {
			t.Fatalf("expected %q in row %d, got %q\n%s", title, i+1, listed, view)
		}
	}
}

func TestSearchRanksCatalogAndScannedTranscriptsWithoutChangingPreview(t *testing.T) {
	newest, project, body, title := row("newest-session"), row("project-session"), row("body-session"), row("Docker-title")
	project.CWD = "/work/docker"
	m := testModel(t, transcript(newest, "assistant", "Current preview text"), transcript(project, "assistant", "project"),
		transcript(body, "assistant", "Docker in the transcript"), transcript(title, "assistant", "title"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	assertSessionOrder(t, m, newest.Title, project.Title, body.Title, title.Title)
	var scans int
	m.search.useCase = usecases.NewSessionSearchUseCase([]ports.SessionTranscriptRepository{scanTranscripts(
		func(_ context.Context, _ []string, match func(entity.SessionEntry) bool) ([]string, error) {
			scans++
			if !match(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "Docker in the transcript"}) {
				t.Fatal("the confirmed pattern did not reach the scanner")
			}
			return []string{body.Ref.ID}, errors.New("one rollout unavailable")
		})})
	typeSearch(m, "DOCKER")
	assertSessionOrder(t, m, title.Title, project.Title, newest.Title, body.Title)
	if scans != 0 {
		t.Fatal("typing must not scan transcripts")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if next := deliver(t, m, cmd); next != nil || scans != 1 {
		t.Fatal("search completion must not reload the preview")
	}
	assertSessionOrder(t, m, title.Title, body.Title, project.Title, newest.Title)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Current preview text") || !strings.Contains(got, "partial") {
		t.Fatalf("expected selected preview and partial-search status: %q", got)
	}
	typeSearch(m, "newest")
	assertSessionOrder(t, m, newest.Title, project.Title, body.Title, title.Title)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	assertSessionOrder(t, m, title.Title, body.Title, project.Title, newest.Title)
	enterCommand(m, "c")
	assertSessionOrder(t, m, newest.Title, project.Title, body.Title, title.Title)
}

func TestSearchRaisesFoldedMatchAndIgnoresCompletionAfterClear(t *testing.T) {
	newest, parent, child := row("newest"), row("parent"), row("Needle-child")
	child.IsSubagent, child.ParentRef = true, parent.Ref
	m := testModel(t, transcript(newest, "assistant", "Selected preview"), transcript(parent, "assistant", "Parent preview"), transcript(child, "assistant", "Child preview"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 4})
	loadInitialSession(t, m)
	var scanContext context.Context
	m.search.useCase = usecases.NewSessionSearchUseCase([]ports.SessionTranscriptRepository{scanTranscripts(
		func(ctx context.Context, _ []string, _ func(entity.SessionEntry) bool) ([]string, error) {
			scanContext = ctx
			return []string{parent.Ref.ID}, errors.New("late partial failure")
		})})
	typeSearch(m, "needle")
	assertSessionOrder(t, m, "▾ parent", child.Title)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Selected preview") {
		t.Fatalf("see the ranked head without losing the selected preview: %q", got)
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected a scan")
	}
	late := cmd()
	enterCommand(m, "c")
	if scanContext == nil || !errors.Is(scanContext.Err(), context.Canceled) {
		t.Fatal(":c did not cancel its scan")
	}
	m.Update(late)
	assertSessionOrder(t, m, newest.Title, "▸ parent")
	if got := ansi.Strip(m.View().Content); strings.Contains(got, "partial") || strings.Contains(got, child.Title) {
		t.Fatalf("stale completion changed list after clear: %q", got)
	}
}

func TestSearchConfirmedWhileCatalogLoadsSearchesNewlyLoadedTranscripts(t *testing.T) {
	first, second := row("first-session"), row("second-session")
	m := testModel(t, transcript(first, "assistant", "Current preview"), transcript(second, "assistant", "Actual needle"))
	m.search.useCase = usecases.NewSessionSearchUseCase([]ports.SessionTranscriptRepository{scanTranscripts(
		func(_ context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
			if !match(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "assistant", Text: "Actual needle"}) || len(ids) != 2 {
				t.Fatalf("search did not receive the loaded catalog or query: %v", ids)
			}
			return []string{second.Ref.ID}, nil
		})})
	typeSearch(m, "needle")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("confirming before load should not search an empty catalog")
	}
	_, cmd := m.Update(m.loadSessions()())
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("catalog load should schedule transcript search alongside initial preview")
	}
	for _, work := range batch {
		m.Update(work())
	}
	assertSessionOrder(t, m, second.Title, first.Title)
}

func TestSearchClearKeepsManuallySelectedDescendant(t *testing.T) {
	newest, parent, child := row("newest"), row("parent"), row("Needle-child")
	child.IsSubagent, child.ParentRef = true, parent.Ref
	m := testModel(t, transcript(newest, "assistant", "Original preview"), transcript(parent, "assistant", "Parent preview"), transcript(child, "assistant", "Selected child preview"))
	loadInitialSession(t, m)
	typeSearch(m, "needle")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	deliver(t, m, cmd)
	if cmd := enterCommand(m, "c"); cmd != nil {
		t.Fatal(":c should not reload the selected transcript")
	}
	assertSessionOrder(t, m, newest.Title, "▾ parent", child.Title)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Selected child preview") {
		t.Fatalf("clearing search switched the preview: %q", got)
	}
}
