package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const deletePopupMinWidth, deletePopupMinHeight = 48, 11

type deletionState struct {
	useCase usecases.DeleteSessionUseCase
	target  entity.SessionMetadata
	running bool
	err     error
}

type sessionDeleted struct {
	ref     entity.SessionRef
	removed map[entity.SessionRef]bool
	err     error
}

func deleteTarget(item *item) entity.SessionMetadata {
	return entity.SessionMetadata{Ref: item.ref, ParentRef: item.parentRef, IsSubagent: item.isSubagent, Title: item.title, CWD: item.cwd}
}

func (m *model) openDelete() {
	m.finishDividerDrag()
	m.settings.mode = deleteMode
	s := &m.deletion
	s.target, s.running, s.err = entity.SessionMetadata{}, false, nil
	if len(m.rows) == 0 {
		s.err = errors.New("No session selected")
		return
	}
	s.target = deleteTarget(m.selectedItem())
	s.err = s.useCase.Check(s.target)
}

func (m *model) updateDelete(key string) tea.Cmd {
	s := &m.deletion
	if s.running {
		return nil
	}
	if key == "esc" {
		m.closeInput()
		if m.cancelPreviewPoll == nil {
			return m.loadPreview()
		}
		return nil
	}
	if key != "enter" || s.err != nil || m.width < deletePopupMinWidth || m.height < deletePopupMinHeight {
		return nil
	}
	if len(m.rows) == 0 || deleteTarget(m.selectedItem()) != s.target {
		s.err = errors.New("Session changed; reopen :delete")
		return nil
	}
	s.running = true
	m.stopPreview()
	ctx, useCase, target := m.ctx, s.useCase, s.target
	removed := m.deletionRefs(target.Ref)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return sessionDeleted{ref: target.Ref, removed: removed, err: useCase.Execute(ctx, target)}
	}
}

func (m *model) acceptDeletion(msg sessionDeleted) tea.Cmd {
	s := &m.deletion
	if !s.running || msg.ref != s.target.Ref {
		return nil
	}
	s.err = msg.err
	if msg.err != nil {
		s.running = false
		return nil
	}

	// Ignore a catalog read started before the native delete completed.
	m.catalogGeneration++
	m.listLoading = true
	var selected entity.SessionRef
	if len(m.rows) != 0 {
		selected = m.selectedItem().ref
	}
	position := m.selected
	removed := m.deletionRefs(msg.ref)
	for ref := range msg.removed {
		removed[ref] = true
	}
	for ref := range removed {
		delete(m.expandedGroups, ref)
		delete(m.search.hits, ref)
	}
	m.items = slices.DeleteFunc(m.items, func(item item) bool { return removed[item.ref] })
	m.search.stopScan()
	m.search.waiting = m.search.query != ""
	if !m.rebuildRows(selected) {
		m.selected = min(position, max(0, len(m.rows)-1))
		m.listTop = 0
	}
	if m.index != nil {
		return m.forgetIndexedSessions(removed)
	}
	s.running = false
	m.closeInput()
	return tea.Batch(m.loadSessions(), m.selectTranscript())
}

func (m *model) deletionRefs(target entity.SessionRef) map[entity.SessionRef]bool {
	children := make(map[entity.SessionRef][]entity.SessionRef)
	for _, item := range m.items {
		if item.isSubagent && item.ref.Source == target.Source {
			children[item.parentRef] = append(children[item.parentRef], item.ref)
		}
	}
	removed := make(map[entity.SessionRef]bool)
	for pending := []entity.SessionRef{target}; len(pending) > 0; {
		ref := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if !removed[ref] {
			removed[ref] = true
			pending = append(pending, children[ref]...)
		}
	}
	return removed
}

func (m *model) deletePopup(background string) string {
	s := &m.deletion
	if m.width < deletePopupMinWidth || m.height < deletePopupMinHeight {
		text := "Resize terminal · Esc"
		if s.running {
			text = "Deleting…"
		}
		return widgets.RenderPopup(background, text, m.width, m.height)
	}
	width := min(64, m.width-6)
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203")).Render("Delete session")
	lines := []string{title}
	if s.target.Ref.ID != "" {
		name := s.target.Title
		if name == "" {
			name = s.target.Ref.ID
		}
		lines = append(lines, m.agentName(s.target.Ref.Source)+" · "+name)
		lines = append(lines, "ID: "+s.target.Ref.ID)
		if s.target.CWD != "" {
			lines = append(lines, "Project: "+s.target.CWD)
		}
	}
	switch {
	case s.running:
		lines = append(lines, "Deleting session…")
	case s.err != nil:
		lines = append(lines, s.err.Error(), "Esc close")
	default:
		lines = append(lines, "Deletes session and subagents.", "This cannot be undone.", "Saved copies or artifacts may remain.", "› Delete (Enter) · Esc back")
	}
	for i := 1; i < len(lines); i++ {
		lines[i] = ansi.Truncate(strings.Join(strings.Fields(ansi.Strip(lines[i])), " "), width, "…")
	}
	return widgets.RenderPopup(background, lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")), m.width, m.height)
}
