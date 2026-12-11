package tui

import (
	"context"
	"fmt"
	"strings"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type inputMode int

const (
	browseMode inputMode = iota
	commandMode
	searchMode
	helpMode
	settingsMode
	quotaMode
	statsMode
	resumeMode
	deleteMode
	previewLinksMode
	relatedMode
	episodeMode
)

type settingsState struct {
	useCase  usecases.SettingsUseCase
	table    entity.TableSettings
	loadErr  error
	editErr  error
	mode     inputMode
	input    textinput.Model
	selected int
	editing  bool

	nativeWidgetEnabled bool
	nativeWidgetErr     error
	syncNativeWidget    func(context.Context) error

	openRouterKeys       ports.OpenRouterKeySettings
	openRouterStatus     ports.OpenRouterKeyStatus
	openRouterUnreadable bool
	openRouterDraftKind  entity.OpenRouterKeyKind
}

type nativeWidgetSynced struct{ err error }

func (m *model) syncNativeWidget() tea.Cmd {
	sync := m.settings.syncNativeWidget
	if sync == nil {
		return nil
	}
	ctx := m.ctx
	return func() tea.Msg { return nativeWidgetSynced{sync(ctx)} }
}

func (m *model) openInput(mode inputMode, prompt, value string) tea.Cmd {
	m.finishDividerDrag()
	m.settings.mode = mode
	m.settings.editErr = nil
	m.settings.input = textinput.New()
	m.settings.input.Prompt = prompt
	m.resizeInput()
	m.settings.input.SetValue(value)
	m.settings.input.CursorEnd()
	return m.settings.input.Focus()
}

func (m *model) resizeInput() {
	input := &m.settings.input
	width := m.width
	if m.settings.mode == settingsMode {
		width = m.settingsEditWidth()
	}
	input.SetWidth(max(1, width-ansi.StringWidth(input.Prompt)-1))
	input.SetCursor(input.Position())
}

func (m *model) closeInput() {
	m.settings.mode = browseMode
	m.settings.input.Blur()
	m.updateStatus()
}

func (m *model) updateInput(msg tea.Msg) tea.Cmd {
	s := &m.settings
	if s.mode == settingsMode {
		return m.updateSettings(msg)
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			searching := s.mode == searchMode
			s.editErr = nil
			m.closeInput()
			if searching {
				m.reorderSearchRows()
			}
			return nil
		case "enter":
			value := strings.TrimSpace(s.input.Value())
			if s.mode == commandMode {
				return m.executeCommand(value)
			}
			return m.confirmSearch(value)
		}
	}
	before := s.input.Value()
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	if s.mode == searchMode && s.input.Value() != before {
		if pattern, err := usecases.CompileSearchPattern(s.input.Value()); err == nil {
			m.search.draft = pattern
			m.reorderSearchRows()
		}
	}
	return cmd
}

func (m *model) executeCommand(command string) tea.Cmd {
	if fields := strings.Fields(command); len(fields) != 0 {
		switch fields[0] {
		case "fa":
			return m.filterAgent(strings.TrimSpace(command[len(fields[0]):]))
		}
	}
	var cmd tea.Cmd
	switch command {
	case "search":
		m.closeInput()
		return m.openEpisodeSearch()
	case "related":
		m.closeInput()
		return m.openRelated()
	case "resume":
		m.closeInput()
		m.openResume()
		return nil
	case "delete":
		m.closeInput()
		m.openDelete()
		return nil
	case "stats":
		m.closeInput()
		return m.openStats()
	case "usage", "quota":
		m.closeInput()
		return m.openQuota()
	case "config":
		return m.openSettings()
	case "help":
		m.openHelp()
		return nil
	case "q":
		cmd = m.quit()
	case "c":
		m.clearSearch()
	case "o":
		m.preview.ToggleTools()
	case "p":
		m.preview.Toggle()
		visible := m.preview.Visible()
		if err := m.settings.useCase.SavePreviewVisibility(m.ctx, visible); err != nil {
			m.settings.editErr = fmt.Errorf("Could not save preview state: %w", err)
		}
		if visible {
			cmd = m.loadPreview()
		} else {
			m.previewFocused = false
			m.stopPreview()
		}
	case "":
	default:
		m.settings.editErr = fmt.Errorf("unknown command :%s", command)
	}
	m.closeInput()
	return cmd
}

func (m *model) filterAgent(agent string) tea.Cmd {
	if len(agent) >= 2 && (agent[0] == '\'' || agent[0] == '"') && agent[len(agent)-1] == agent[0] {
		agent = strings.TrimSpace(agent[1 : len(agent)-1])
	}
	var selected entity.SessionRef
	if len(m.rows) != 0 {
		selected = m.selectedItem().ref
	}
	m.agentFilter = strings.ToLower(agent)
	m.listTop = 0
	kept := m.rebuildRows(selected)
	m.closeInput()
	if kept {
		return nil
	}
	return m.selectTranscript()
}
