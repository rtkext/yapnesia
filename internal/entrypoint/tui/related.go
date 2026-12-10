package tui

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const relatedLimit = 50

type relatedState struct {
	id     uint64
	cancel context.CancelFunc
	rows   []entity.RelatedSession
	picker *widgets.Picker
	err    error
}

type relatedLoaded struct {
	id   uint64
	rows []entity.RelatedSession
	err  error
}

func (s *relatedState) stop() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (m *model) openRelated() tea.Cmd {
	m.finishDividerDrag()
	m.settings.mode = relatedMode
	s := &m.related
	s.stop()
	*s = relatedState{id: s.id + 1}
	if len(m.rows) == 0 {
		s.err = errors.New("No session selected")
		return nil
	}
	if m.index == nil {
		s.err = errors.New("Local session index is unavailable")
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	s.cancel = cancel
	id, ref, index := s.id, m.selectedItem().ref, m.index
	return func() tea.Msg {
		rows, err := index.Related(ctx, ref, relatedLimit)
		return relatedLoaded{id: id, rows: rows, err: err}
	}
}

func (m *model) acceptRelated(msg relatedLoaded) tea.Cmd {
	s := &m.related
	if m.settings.mode != relatedMode || s.cancel == nil || msg.id != s.id {
		return nil
	}
	s.stop()
	s.rows, s.err = msg.rows, msg.err
	if len(s.rows) == 0 {
		return nil
	}
	options := make([]widgets.PickerOption, len(s.rows))
	for i, row := range s.rows {
		reason := "Same project"
		switch row.Relation {
		case entity.RelatedParent:
			reason = "Parent"
		case entity.RelatedChild:
			reason = "Child"
		}
		meta := row.Metadata
		options[i] = widgets.PickerOption{
			Label:  reason + " · " + m.agentName(meta.Ref.Source) + " · " + cmp.Or(strings.TrimSpace(meta.Title), meta.Ref.ID),
			Search: meta.CWD + " " + meta.Ref.ID,
		}
	}
	picker, cmd := widgets.NewPicker(options, 0)
	picker.Resize(m.relatedWidth())
	s.picker = &picker
	return cmd
}

func (m *model) updateRelated(msg tea.Msg) tea.Cmd {
	s := &m.related
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			s.stop()
			*s = relatedState{id: s.id}
			m.closeInput()
			return nil
		case "enter":
			if s.picker != nil && m.width >= 24 && m.relatedPickerHeight() > 1 {
				if i, ok := s.picker.Selected(); ok {
					return m.selectRelated(s.rows[i])
				}
			}
			return nil
		}
	}
	if s.picker != nil {
		return s.picker.Update(msg)
	}
	return nil
}

func (m *model) selectRelated(row entity.RelatedSession) tea.Cmd {
	if !m.indexState.catalogFull {
		m.related.err = errors.New("Full session catalog is still loading")
		return nil
	}
	ref := row.Metadata.Ref
	if row.Scope.Source != ref.Source || !m.index.UnambiguousScope(row.Scope) {
		m.related.err = errors.New("Cannot jump to a session across multiple stores")
		return nil
	}
	index := -1
	for i, row := range m.items {
		if row.ref != ref {
			continue
		}
		if index >= 0 {
			m.related.err = errors.New("Session ID is ambiguous in this catalog")
			return nil
		}
		index = i
	}
	if index < 0 {
		m.related.err = errors.New("Session is not in the current catalog")
		return nil
	}
	if m.agentFilter != "" && !strings.EqualFold(m.agentFilter, string(ref.Source)) {
		m.agentFilter = ""
	}
	m.revealRelatedParents(m.items[index])
	m.listTop, m.previewFocused = 0, false
	m.rebuildRows(ref)
	m.related = relatedState{id: m.related.id}
	m.closeInput()
	return m.selectTranscript()
}

func (m *model) revealRelatedParents(target item) {
	if target.parentRef.ID == "" {
		return
	}
	parents := make(map[entity.SessionRef]entity.SessionRef, len(m.items))
	for _, row := range m.items {
		parents[row.ref] = row.parentRef
	}
	if m.expandedGroups == nil {
		m.expandedGroups = make(map[entity.SessionRef]bool)
	}
	for ref := target.parentRef; ref.ID != "" && ref.Source == target.ref.Source && ref != target.ref; {
		next, ok := parents[ref]
		if !ok {
			break // Missing parent or repeated node.
		}
		m.expandedGroups[ref] = true
		delete(parents, ref)
		ref = next
	}
}

func (m *model) relatedWidth() int { return min(76, max(1, m.width-4)) }

func (m *model) relatedPickerHeight() int {
	height := m.height - 4
	if m.related.err != nil {
		height--
	}
	return min(12, height)
}

func (m *model) relatedPopup(background string) string {
	s := &m.related
	width := m.relatedWidth()
	lines := []string{"Related sessions"}
	switch {
	case m.height < 5:
		lines = []string{"Resize · Esc"}
	case s.picker != nil:
		lines = append(lines, s.picker.View(width, m.relatedPickerHeight())...)
	case s.cancel != nil:
		lines = append(lines, "Loading related sessions…")
	case s.err == nil:
		lines = append(lines, "No related sessions")
	}
	if s.err != nil && m.height >= 5 {
		lines = append(lines, s.err.Error())
	}
	for i, line := range lines {
		if i == 0 || s.picker == nil || (s.err != nil && i == len(lines)-1) {
			lines[i] = widgets.RenderRow([]widgets.Cell{{Text: line}}, width)
		}
	}
	return widgets.RenderPopup(background, lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")), m.width, m.height)
}
