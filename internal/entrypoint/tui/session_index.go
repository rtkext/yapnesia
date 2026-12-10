package tui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
)

const warmCatalogLimit = 128
const indexRefreshInterval = 150 * time.Millisecond

type sessionIndex interface {
	Catalog(context.Context, []entity.SessionSource, int) ([]entity.SessionMetadata, error)
	Inspect(context.Context, entity.SessionRef) (entity.SessionInspection, error)
	Search(context.Context, usecases.SearchPattern, []entity.SessionRef) (map[entity.SessionRef]bool, error)
	Related(context.Context, entity.SessionRef, int) ([]entity.RelatedSession, error)
	UnambiguousScope(entity.SessionIndexScope) bool
	Stats(context.Context, time.Time, time.Time) (entity.TokenUsageTotals, error)
	Step(context.Context) (usecases.SessionIndexUpdate, error)
	Forget(context.Context, []entity.SessionRef) error
}

type indexState struct {
	stepPending, stepAgain, completed     bool
	catalogPending, catalogFull           bool
	catalogDirty, searchDirty, statsDirty bool
	refreshPending                        bool
	forgets                               int
	removed                               map[entity.SessionRef]bool
}

type indexStepCompleted struct {
	update usecases.SessionIndexUpdate
}
type indexForgotten struct{ err error }
type indexRefresh struct{}

func (m *model) startIndexStep() tea.Cmd {
	s := &m.indexState
	if m.index == nil || s.stepPending || s.forgets > 0 {
		return nil
	}
	s.stepPending = true
	ctx, index := m.ctx, m.index
	return func() tea.Msg {
		// Failed streams are retried on the next pass. Other streams can still advance.
		update, _ := index.Step(ctx)
		return indexStepCompleted{update: update}
	}
}

func (m *model) acceptIndexStep(msg indexStepCompleted) tea.Cmd {
	s := &m.indexState
	s.stepPending = false
	update := msg.update
	s.catalogDirty = s.catalogDirty || update.Catalog
	s.searchDirty = s.searchDirty || (update.Transcript && m.search.query != "")
	s.statsDirty = s.statsDirty || (update.Usage && m.settings.mode == statsMode)
	var step tea.Cmd
	if update.More {
		step = m.startIndexStep()
	} else {
		s.completed = true
		if m.listLoading {
			s.catalogDirty = true
		}
		if s.stepAgain {
			s.stepAgain = false
			step = m.startIndexStep()
		}
	}
	return tea.Batch(step, m.scheduleIndexRefresh())
}

func (m *model) scheduleIndexRefresh() tea.Cmd {
	s := &m.indexState
	if s.refreshPending || s.forgets > 0 || !((s.catalogDirty && !s.catalogPending) ||
		(s.statsDirty && m.settings.mode == statsMode && m.stats.cancel == nil) ||
		(s.searchDirty && m.search.query != "" && s.catalogFull && !m.listLoading && m.search.cancel == nil)) {
		return nil
	}
	s.refreshPending = true
	return pollAfter(m.ctx, indexRefreshInterval, indexRefresh{})
}

func (m *model) refreshIndexViews() tea.Cmd {
	s := &m.indexState
	s.refreshPending = false
	if s.forgets > 0 {
		return nil
	}
	var catalog, search, stats tea.Cmd
	if s.catalogDirty && !s.catalogPending {
		catalog = m.loadIndexedCatalog(0)
	} else if !s.catalogPending {
		search = m.refreshIndexSearch()
	}
	if s.statsDirty && m.settings.mode == statsMode && m.stats.cancel == nil {
		stats = m.readStats(true)
	}
	return tea.Batch(catalog, search, stats)
}

func (m *model) loadIndexedCatalog(limit int) tea.Cmd {
	s := &m.indexState
	if s.catalogPending || s.forgets > 0 {
		return nil
	}
	s.catalogPending, s.catalogDirty = true, false
	ctx, index, sources := m.ctx, m.index, m.sessionSources
	generation, completed := m.catalogGeneration, s.completed
	return func() tea.Msg {
		rows, err := index.Catalog(ctx, sources, limit)
		return sessionsLoaded{sessions: rows, err: err, generation: generation, indexed: true, warm: limit > 0, indexCompleted: completed}
	}
}

func (m *model) acceptIndexedCatalog(msg sessionsLoaded) tea.Cmd {
	s := &m.indexState
	s.catalogPending = false
	if msg.generation != m.catalogGeneration {
		return m.scheduleIndexRefresh()
	}
	if len(s.removed) != 0 {
		msg.sessions = slices.DeleteFunc(msg.sessions, func(row entity.SessionMetadata) bool { return s.removed[row.Ref] })
	}
	m.listLoading = msg.err == nil && len(msg.sessions) == 0 && !msg.indexCompleted
	preview := m.applyCatalog(msg)
	if msg.warm {
		return tea.Batch(preview, m.loadIndexedCatalog(0))
	}
	s.catalogFull = true
	s.searchDirty = m.search.query != ""
	return tea.Batch(preview, m.refreshIndexSearch(), m.scheduleIndexRefresh())
}

func (m *model) refreshIndexSearch() tea.Cmd {
	s := &m.indexState
	if !s.searchDirty || m.search.query == "" || !s.catalogFull || m.listLoading || m.search.cancel != nil {
		return nil
	}
	return m.startSearchScan()
}

func (m *model) forgetIndexedSessions(removed map[entity.SessionRef]bool) tea.Cmd {
	s := &m.indexState
	if s.removed == nil {
		s.removed = make(map[entity.SessionRef]bool)
	}
	refs := make([]entity.SessionRef, 0, len(removed))
	for ref := range removed {
		s.removed[ref] = true
		refs = append(refs, ref)
	}
	s.forgets++
	ctx, index := m.ctx, m.index
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return indexForgotten{err: index.Forget(ctx, refs)}
	}
}

func (m *model) acceptIndexForget(msg indexForgotten) tea.Cmd {
	s := &m.indexState
	s.forgets--
	if s.forgets > 0 {
		return nil
	}
	m.deletion.running = false
	if msg.err == nil {
		m.closeInput()
	} else {
		m.deletion.err = fmt.Errorf("Session deleted; cache update failed: %w", msg.err)
	}
	s.catalogDirty = true
	s.stepAgain = s.stepPending
	return tea.Batch(m.loadIndexedCatalog(0), m.startIndexStep(), m.selectTranscript())
}
