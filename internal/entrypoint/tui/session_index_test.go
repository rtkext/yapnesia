package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type testSessionIndex struct {
	catalog func(int) ([]entity.SessionMetadata, error)
	inspect func(entity.SessionRef) (entity.SessionInspection, error)
	search  func(usecases.SearchPattern, []entity.SessionRef) (map[entity.SessionRef]bool, error)
	related func(context.Context, entity.SessionRef, int) ([]entity.RelatedSession, error)
	canJump func(entity.SessionIndexScope) bool
	stats   func(time.Time, time.Time) (entity.TokenUsageTotals, error)
	step    func() (usecases.SessionIndexUpdate, error)
	forget  func([]entity.SessionRef) error
}

func (i testSessionIndex) Catalog(_ context.Context, _ []entity.SessionSource, limit int) ([]entity.SessionMetadata, error) {
	return i.catalog(limit)
}
func (i testSessionIndex) Inspect(_ context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
	return i.inspect(ref)
}
func (i testSessionIndex) Search(_ context.Context, pattern usecases.SearchPattern, refs []entity.SessionRef) (map[entity.SessionRef]bool, error) {
	return i.search(pattern, refs)
}
func (i testSessionIndex) Related(ctx context.Context, ref entity.SessionRef, limit int) ([]entity.RelatedSession, error) {
	return i.related(ctx, ref, limit)
}
func (i testSessionIndex) UnambiguousScope(scope entity.SessionIndexScope) bool {
	return i.canJump != nil && i.canJump(scope)
}
func (i testSessionIndex) Stats(_ context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	return i.stats(since, until)
}
func (i testSessionIndex) Step(context.Context) (usecases.SessionIndexUpdate, error) {
	return i.step()
}
func (i testSessionIndex) Forget(_ context.Context, refs []entity.SessionRef) error {
	return i.forget(refs)
}

func testBatch(t *testing.T, cmd tea.Cmd) []tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected commands")
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		return batch
	}
	t.Fatal("expected a batch")
	return nil
}

func TestIndexedStartupPaintsWarmPageAndSearchesFullCatalog(t *testing.T) {
	first, later := row("warm-session"), row("older-session")
	raw := transcript(first, "assistant", "Current provider transcript")
	cached := transcript(first, "assistant", "Previous indexed transcript")
	raw.Revision, cached.Revision = "current", "previous"
	m := testModel(t, raw)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	m.getter = getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		t.Fatal("warm startup must not enumerate the provider")
		return nil, nil
	})
	m.index = testSessionIndex{
		catalog: func(limit int) ([]entity.SessionMetadata, error) {
			switch limit {
			case 128:
				return []entity.SessionMetadata{first}, nil
			case 0:
				return []entity.SessionMetadata{first, later}, nil
			default:
				t.Fatalf("unexpected catalog limit %d", limit)
				return nil, nil
			}
		},
		inspect: func(ref entity.SessionRef) (entity.SessionInspection, error) { return cached, nil },
		search: func(pattern usecases.SearchPattern, refs []entity.SessionRef) (map[entity.SessionRef]bool, error) {
			if !pattern.Match("Needle in body") || !slices.Contains(refs, later.Ref) {
				t.Fatalf("search missed rows outside the warm page: %v", refs)
			}
			return map[entity.SessionRef]bool{later.Ref: true}, nil
		},
	}
	work := testBatch(t, deliver(t, m, m.Init()))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, first.Title) || strings.Contains(got, later.Title) {
		t.Fatalf("expected the warm page without waiting for the full catalog: %q", got)
	}
	typeSearch(m, "needle")
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("initial search should wait for the full catalog")
	}
	for _, cmd := range work {
		msg := cmd()
		_, next := m.Update(msg)
		if _, ok := msg.(sessionsLoaded); ok {
			deliver(t, m, next)
		}
	}
	assertSessionOrder(t, m, later.Title, first.Title)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Previous indexed transcript") {
		t.Fatalf("selection should retain the indexed preview: %q", got)
	}
	_, live := m.Update(previewPoll{id: m.inspectionID})
	deliver(t, m, live)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Current provider transcript") {
		t.Fatalf("direct poll missed the update after cached preview: %q", got)
	}
}

func TestIndexedColdStartupWaitsForTerminalEmpty(t *testing.T) {
	m := testModel(t)
	reads := 0
	m.index = testSessionIndex{
		catalog: func(int) ([]entity.SessionMetadata, error) { return nil, nil },
		step: func() (usecases.SessionIndexUpdate, error) {
			reads++
			return usecases.SessionIndexUpdate{More: reads == 1}, nil
		},
	}
	init := testBatch(t, m.Init())
	deliver(t, m, deliver(t, m, init[0]))
	continued := deliver(t, m, init[1])
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Loading sessions") || strings.Contains(got, "No sessions") {
		t.Fatalf("cold cache flashed an empty history: %q", got)
	}
	deliver(t, m, deliver(t, m, deliver(t, m, continued)))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "No sessions") || strings.Contains(got, "Loading sessions") {
		t.Fatalf("a completed empty history never left loading: %q", got)
	}
}

func TestIndexedStatsRefreshCoalescesAndPreservesCurrentView(t *testing.T) {
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 56, Height: 12})
	calls := 0
	m.index = testSessionIndex{stats: func(since, until time.Time) (entity.TokenUsageTotals, error) {
		calls++
		if days := until.Sub(since).Hours() / 24; days < 29 || days > 31 {
			t.Fatalf("refresh changed the period: %v to %v", since, until)
		}
		rows := entity.TokenUsageTotals{{Agent: entity.SessionSourceCodex, Model: "other-model", Project: "/work/other-project"}: {Total: 901}}
		for i := range 12 {
			project := fmt.Sprintf("/work/project-%02d", i)
			rows[entity.TokenUsageKey{Agent: entity.SessionSourceCodex, Model: "wanted-model", Project: project}] = entity.TokenUsage{Total: int64(calls) * 100}
		}
		if calls == 1 {
			return rows, usecases.ErrSessionIndexIncomplete
		}
		return rows, nil
	}}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	deliver(t, m, enterCommand(m, "stats"))
	key(tea.KeyTab)
	key(tea.KeyEnter)
	m.Update(tea.PasteMsg{Content: "wanted"})
	key(tea.KeyEnter)
	for range 10 {
		key(tea.KeyPgDown)
	}
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "project-11") || !strings.Contains(got, "Incomplete data") {
		t.Fatalf("partial indexed usage not shown: %q", got)
	}
	update := indexStepCompleted{update: usecases.SessionIndexUpdate{Usage: true}}
	_, refresh := m.Update(update)
	if _, duplicate := m.Update(update); duplicate != nil {
		t.Fatal("usage changes scheduled duplicate refreshes")
	}
	query := deliver(t, m, refresh)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "project-11") || strings.Contains(got, "Loading usage") {
		t.Fatalf("refresh hid existing partial data: %q", got)
	}
	deliver(t, m, query)
	if got := ansi.Strip(m.View().Content); calls != 2 || !strings.Contains(got, "wanted-model") || !strings.Contains(got, "project-11") || !strings.Contains(got, "200") || strings.Contains(got, "Incomplete data") {
		t.Fatalf("expected updated usage with filter and scroll intact after %d queries: %q", calls, got)
	}
}

func TestIndexedDeletionDoesNotResurrectStaleRows(t *testing.T) {
	target, child, next := row("target-session"), row("child-session"), row("next-session")
	child.ParentRef, child.IsSubagent = target.Ref, true
	m := testModel(t, transcript(target, "assistant", "Selected for deletion"), transcript(next, "assistant", "Still present"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	loadInitialSession(t, m)
	m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{target, child, next}})
	m.deletion.useCase = deleteUseCase(t, testDeleter(func(context.Context, string) error { return nil }))
	var forgotten bool
	m.index = testSessionIndex{
		catalog: func(int) ([]entity.SessionMetadata, error) {
			if !forgotten {
				t.Fatal("read from cache before invalidating the native deletion")
			}
			return []entity.SessionMetadata{target, child, next}, nil
		},
		inspect: func(ref entity.SessionRef) (entity.SessionInspection, error) {
			if ref != next.Ref {
				t.Fatalf("resurrected deleted selection %q", ref.ID)
			}
			return transcript(next, "assistant", "Still present"), nil
		},
		forget: func(refs []entity.SessionRef) error {
			if len(refs) != 2 || !slices.Contains(refs, target.Ref) || !slices.Contains(refs, child.Ref) {
				t.Fatalf("known descendants were not invalidated: %v", refs)
			}
			forgotten = true
			return fmt.Errorf("cache unavailable")
		},
	}
	enterCommand(m, "delete")
	forget := deliver(t, m, pressDeleteKey(m, tea.KeyEnter))
	if _, quit := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); quit != nil {
		t.Fatal("quitting could cancel index invalidation after native deletion")
	}
	deliver(t, m, deliver(t, m, forget))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Session deleted; cache update failed") {
		t.Fatalf("cache error must not be reported as a native deletion error: %q", got)
	}
	pressDeleteKey(m, tea.KeyEscape)
	if got := ansi.Strip(m.View().Content); !forgotten || !strings.Contains(got, next.Title) || strings.Contains(got, target.Title) || strings.Contains(got, child.Title) {
		t.Fatalf("stale cache changed the result of native deletion: %q", got)
	}
}

func TestIndexPollReloadsChangesWrittenByAnotherInstance(t *testing.T) {
	gone := row("externally-forgotten")
	m := testModel(t, transcript(gone, "user", "Initial transcript"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	loadInitialSession(t, m)
	m.indexState.completed = true
	m.index = testSessionIndex{
		catalog: func(int) ([]entity.SessionMetadata, error) {
			return []entity.SessionMetadata{}, fmt.Errorf("another provider is unavailable")
		},
		step: func() (usecases.SessionIndexUpdate, error) { return usecases.SessionIndexUpdate{}, nil },
	}
	_, poll := m.Update(sessionsPoll{})
	results := make(chan tea.Msg, 3)
	for _, cmd := range testBatch(t, poll) {
		go func() { results <- cmd() }()
	}
	deadline := time.After(time.Second)
	for {
		select {
		case msg := <-results:
			if _, ok := msg.(indexRefresh); ok {
				_, query := m.Update(msg)
				deliver(t, m, query)
				if len(m.items) != 0 {
					t.Fatalf("periodic poll did not reload cache after an external writer: %v", m.items)
				}
				return
			}
		case <-deadline:
			t.Fatal("periodic poll did not schedule an indexed catalog reload")
		}
	}
}

func TestPreviewMarksLastSnapshotWhenLiveReadFails(t *testing.T) {
	session := row("offline-session")
	m := testModel(t, transcript(session, "assistant", "Last known transcript"))
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	loadInitialSession(t, m)
	m.inspector = inspectSession(func(context.Context, entity.SessionRef) (entity.SessionInspection, error) {
		return entity.SessionInspection{}, fmt.Errorf("provider history unavailable")
	})
	_, refresh := m.Update(previewPoll{id: m.inspectionID})
	deliver(t, m, refresh)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Live read failed") || !strings.Contains(got, "Last known transcript") {
		t.Fatalf("failed live read must label, not hide, the last transcript: %q", got)
	}
}
