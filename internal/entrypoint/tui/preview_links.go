package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"yapnesia/internal/application/usecases"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
)

type previewLinksState struct {
	opener   usecases.PreviewLinkUseCase
	choices  []widgets.Link
	selected int
	cwd      string
	path     string
	notice   string
	file     widgets.TextPreview
	err      error
	id       uint64
	cancel   context.CancelFunc
}

type previewLinkOpened struct {
	id   uint64
	file usecases.LinkedFile
	err  error
}

func (m *model) showPreviewLinks() {
	if !m.previewFocused || !m.preview.Visible() || !m.previewReady || len(m.rows) == 0 {
		return
	}
	m.enterPreviewLinks(m.preview.Links())
}

func (m *model) enterPreviewLinks(choices []widgets.Link) {
	m.finishDividerDrag()
	m.links.choices = choices
	m.links.selected = 0
	m.links.cwd = m.selectedItem().cwd
	m.settings.mode = previewLinksMode
	m.settings.editErr = nil
	m.updateStatus()
}

func (s *previewLinksState) stop() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (m *model) closePreviewLinks() {
	m.links.stop()
	m.links = previewLinksState{opener: m.links.opener, id: m.links.id}
	m.closeInput()
}

func (m *model) updatePreviewLinks(key string) tea.Cmd {
	s := &m.links
	if key == "esc" {
		m.closePreviewLinks()
		return nil
	}
	if s.path != "" {
		switch key {
		case "gg", "G":
			s.file.ScrollToEdge(key == "G")
		case "up", "k":
			s.file.ScrollLines(-1)
		case "down", "j":
			s.file.ScrollLines(1)
		case "pgup":
			s.file.ScrollLines(-max(1, m.height-2))
		case "pgdown":
			s.file.ScrollLines(max(1, m.height-2))
		case "left", "h":
			s.file.ScrollColumns(-4)
		case "right", "l":
			s.file.ScrollColumns(4)
		}
		return nil
	}
	if s.cancel != nil || len(s.choices) == 0 {
		return nil
	}
	switch key {
	case "up", "k":
		s.selected = max(0, s.selected-1)
		s.err = nil
	case "down", "j":
		s.selected = min(len(s.choices)-1, s.selected+1)
		s.err = nil
	case "enter":
		return m.openSelectedPreviewLink()
	}
	return nil
}

func (m *model) openSelectedPreviewLink() tea.Cmd {
	s := &m.links
	ctx, cancel := context.WithCancel(m.ctx)
	s.cancel, s.err = cancel, nil
	s.id++
	id, opener, cwd, target := s.id, s.opener, s.cwd, s.choices[s.selected].Target
	return func() tea.Msg {
		file, err := opener.Execute(ctx, cwd, target)
		return previewLinkOpened{id: id, file: file, err: err}
	}
}

func (m *model) applyPreviewLink(msg previewLinkOpened) {
	s := &m.links
	if m.settings.mode != previewLinksMode || s.cancel == nil || msg.id != s.id {
		return
	}
	s.stop()
	if msg.err != nil {
		s.err = msg.err
		return
	}
	if msg.file.Path == "" {
		m.closePreviewLinks()
		return
	}
	left, _ := m.split.Widths(m.width)
	s.path = msg.file.Path
	s.file = widgets.NewTextPreview(msg.file.Text, msg.file.Line, left, m.height-2)
	if msg.file.Line > 0 && !s.file.ContainsLine(msg.file.Line) {
		s.notice = fmt.Sprintf("Line %d is outside this preview", msg.file.Line)
	} else if msg.file.Truncated {
		s.notice = "Showing file prefix only"
	}
	m.updateStatus()
}

func (m *model) previewLinksView(width, height int) []string {
	s := &m.links
	lines := make([]string, height)
	if s.path != "" {
		lines[0] = widgets.RenderRow([]widgets.Cell{{Text: "FILE " + filepath.Base(s.path)}}, width)
		copy(lines[1:], strings.Split(s.file.View(), "\n"))
		return lines
	}
	lines[0] = "LINKS"
	if len(s.choices) == 0 {
		lines[1] = "No links in this preview"
		return lines
	}
	end := height
	if s.err != nil || s.cancel != nil {
		end--
		status := "Opening link…"
		if s.err != nil {
			status = "Could not open link: " + s.err.Error()
		}
		lines[end] = widgets.RenderRow([]widgets.Cell{{Text: status}}, width)
	}
	start := max(0, s.selected-end+2)
	for i := start; i < len(s.choices) && i-start+1 < end; i++ {
		link := s.choices[i]
		marker := " "
		if i == s.selected {
			marker = ">"
		}
		label := link.Target
		if link.Label != "" && link.Label != link.Target {
			label = link.Label + " · " + link.Target
		}
		lines[i-start+1] = widgets.RenderRow([]widgets.Cell{{Text: marker, Width: 1}, {Text: label}}, width)
	}
	return lines
}
