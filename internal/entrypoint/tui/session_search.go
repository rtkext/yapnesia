package tui

import (
	"context"
	"fmt"
	"strings"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
)

type searchState struct {
	useCase usecases.SessionSearchUseCase
	query   string
	pattern usecases.SearchPattern
	draft   usecases.SearchPattern
	hits    map[entity.SessionRef]bool
	err     error
	cancel  context.CancelFunc
	id      uint64
	waiting bool
}

type searchCompleted struct {
	id   uint64
	hits map[entity.SessionRef]bool
	err  error
}

func (m *model) searchRanks() []int {
	s := &m.search
	query, pattern, hits := s.query, s.pattern, s.hits
	if draft := strings.TrimSpace(m.settings.input.Value()); m.settings.mode == searchMode && draft != query {
		query, pattern, hits = draft, s.draft, nil
	}
	if query == "" {
		return nil
	}
	ranks := make([]int, len(m.items))
	for i, item := range m.items {
		switch {
		case item.title != "" && pattern.Match(item.title):
			ranks[i] = 3
		case hits[item.ref]:
			ranks[i] = 2
		case item.cwd != "" && (pattern.Match(item.fields[columnProject]) || pattern.Match(item.cwd)):
			ranks[i] = 1
		}
	}
	return ranks
}

func (m *model) reorderSearchRows() {
	var selected entity.SessionRef
	if len(m.rows) != 0 {
		selected = m.selectedItem().ref
	}
	m.rebuildRows(selected)
	query := m.search.query
	if m.settings.mode == searchMode {
		query = strings.TrimSpace(m.settings.input.Value())
	}
	m.listTop = 0
	if query != "" {
		m.listTop = 1
	}
	m.updateStatus()
}

func (s *searchState) stopScan() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (m *model) clearSearch() {
	m.search.stopScan()
	m.search.query, m.search.pattern, m.search.hits, m.search.err = "", usecases.SearchPattern{}, nil, nil
	m.search.waiting = false
	m.indexState.searchDirty = false
	m.reorderSearchRows()
}

func (m *model) confirmSearch(query string) tea.Cmd {
	m.closeInput()
	if query == "" {
		m.clearSearch()
		return nil
	}
	pattern, err := usecases.CompileSearchPattern(query)
	if err != nil {
		m.settings.editErr = fmt.Errorf("invalid search pattern: %w", err)
		m.reorderSearchRows()
		return nil
	}
	s := &m.search
	s.stopScan()
	if s.query != query {
		s.hits = nil
	}
	s.query, s.pattern, s.err = query, pattern, nil
	if (m.index != nil && !m.indexState.catalogFull) || (m.listLoading && len(m.items) == 0) {
		s.waiting = true
		m.reorderSearchRows()
		return nil
	}
	return m.startSearchScan()
}

func (m *model) startSearchScan() tea.Cmd {
	s := &m.search
	s.waiting, s.err = false, nil
	m.indexState.searchDirty = false
	ctx, cancel := context.WithCancel(m.ctx)
	s.cancel = cancel
	s.id++
	id, search, pattern, index := s.id, s.useCase, s.pattern, m.index
	refs := make([]entity.SessionRef, len(m.items))
	for i, item := range m.items {
		refs[i] = item.ref
	}
	m.reorderSearchRows()
	return func() tea.Msg {
		if index != nil {
			hits, err := index.Search(ctx, pattern, refs)
			return searchCompleted{id: id, hits: hits, err: err}
		}
		hits, err := search.Execute(ctx, pattern, refs)
		return searchCompleted{id: id, hits: hits, err: err}
	}
}

func (s searchState) status() string {
	if s.query == "" {
		return ""
	}
	if s.err != nil {
		return "Search partial /" + s.query
	}
	if s.cancel != nil || s.waiting {
		return "Searching /" + s.query
	}
	return "Search /" + s.query
}

// Selecting an auto-revealed descendant is an explicit drill-down, so it remains visible after clear.
func (m *model) keepSearchSelectionVisible() {
	if m.search.query == "" || len(m.rows) == 0 {
		return
	}
	depth := m.rows[m.selected].depth
	for i := m.selected - 1; i >= 0 && depth > 0; i-- {
		row := m.rows[i]
		if row.depth < depth {
			if m.expandedGroups == nil {
				m.expandedGroups = make(map[entity.SessionRef]bool)
			}
			m.expandedGroups[m.items[row.index].ref] = true
			depth = row.depth
		}
	}
}
