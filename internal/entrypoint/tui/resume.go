package tui

import (
	"errors"
	"strings"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var resumeActions = [...]string{"Resume CLI", "Copy resume"}

type resumeState struct {
	useCase usecases.ResumeUseCase
	prepare func(entity.ResumeCommand) (func() error, error)
	launch  func() error

	command  entity.ResumeCommand
	selected int
	err      error
}

func (m *model) openResume() {
	m.finishDividerDrag()
	m.settings.mode = resumeMode
	s := &m.resume
	s.selected, s.command, s.err = 0, entity.ResumeCommand{}, nil
	if len(m.rows) == 0 {
		s.err = errors.New("No session selected")
		return
	}
	item := m.selectedItem()
	s.command, s.err = s.useCase.Execute(entity.SessionMetadata{Ref: item.ref, CWD: item.cwd, IsSubagent: item.isSubagent})
}

func (m *model) updateResume(key string) tea.Cmd {
	s := &m.resume
	if key == "esc" {
		m.closeInput()
		return nil
	}
	if s.command.Executable == "" {
		return nil
	}
	switch key {
	case "up", "k":
		s.selected = max(0, s.selected-1)
	case "down", "j":
		s.selected = min(len(resumeActions)-1, s.selected+1)
	case "enter":
		if m.width < 24 || m.height < 5 {
			return nil
		}
		if s.selected == 1 {
			m.closeInput()
			return tea.SetClipboard(usecases.ResumeShell(s.command))
		}
		s.launch, s.err = s.prepare(s.command)
		if s.err == nil {
			return m.quit()
		}
	}
	return nil
}

func (m *model) resumePopup(background string) string {
	s := &m.resume
	width := min(56, m.width-6)
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")).Render("Resume session")
	lines := []string{title}
	if s.command.Executable != "" {
		for i, action := range resumeActions {
			marker := "  "
			if i == s.selected {
				marker = "› "
			}
			lines = append(lines, marker+action)
		}
	}
	if s.err != nil {
		lines = append(lines, widgets.RenderRow([]widgets.Cell{{Text: s.err.Error(), Foreground: lipgloss.Color("214")}}, width))
	}
	rows := m.height - 2
	if rows < 3 {
		lines = []string{"Resize · Esc"}
	} else if len(lines) > rows {
		lines = lines[len(lines)-rows:]
	}
	return widgets.RenderPopup(background, lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")), m.width, m.height)
}
