package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
	widgets "ass/pkg/tui"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type inputMode int

const (
	browseMode inputMode = iota
	commandMode
	searchMode
	settingsMode
	quotaMode
)

type settingsState struct {
	useCase usecases.SettingsUseCase
	table   entity.TableSettings
	loadErr error
	editErr error
	mode    inputMode
	input   textinput.Model
	draft   [3]string
	field   int
}

var settingsPrompts = [...]string{"columns = ", "date_mode = ", "date_format = "}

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
	input.SetWidth(max(1, m.width-ansi.StringWidth(input.Prompt)-1))
	input.SetCursor(input.Position())
}

func (m *model) closeInput() {
	m.settings.mode = browseMode
	m.settings.input.Blur()
	m.updateStatus()
}

func (m *model) updateInput(msg tea.Msg) tea.Cmd {
	s := &m.settings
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
			if s.mode == searchMode {
				return m.confirmSearch(value)
			}
			return m.saveSettings()
		case "tab", "shift+tab":
			if s.mode == settingsMode {
				s.draft[s.field] = s.input.Value()
				delta := 1
				if key.String() == "shift+tab" {
					delta = -1
				}
				s.field = (s.field + delta + len(settingsPrompts)) % len(settingsPrompts)
				return m.openInput(settingsMode, settingsPrompts[s.field], s.draft[s.field])
			}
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

func (m *model) saveSettings() tea.Cmd {
	s := &m.settings
	s.draft[s.field] = s.input.Value()
	table := entity.TableSettings{DateMode: entity.DateMode(strings.TrimSpace(s.draft[1])), DateFormat: s.draft[2]}
	if err := json.Unmarshal([]byte(s.draft[0]), &table.Columns); err != nil {
		s.editErr = fmt.Errorf("expected an array of quoted column names: %w", err)
		return nil
	}
	if err := s.useCase.Save(m.ctx, table); err != nil {
		s.editErr = err
		return nil
	}
	s.table, s.loadErr, s.editErr = table, nil, nil
	m.activityNow = time.Now()
	m.closeInput()
	return m.nextActivityTick()
}

func (m *model) executeCommand(command string) tea.Cmd {
	if fields := strings.Fields(command); len(fields) != 0 && fields[0] == "fa" {
		return m.filterAgent(strings.TrimSpace(command[len(fields[0]):]))
	}
	var cmd tea.Cmd
	switch command {
	case "quota":
		m.closeInput()
		return m.openQuota()
	case "config":
		s := &m.settings
		columns := make([]string, len(s.table.Columns))
		for i, name := range s.table.Columns {
			columns[i] = strconv.Quote(name)
		}
		s.draft = [3]string{"[" + strings.Join(columns, ", ") + "]", string(s.table.DateMode), s.table.DateFormat}
		s.field = 0
		return m.openInput(settingsMode, settingsPrompts[0], s.draft[0])
	case "q":
		m.stopPreview()
		cmd = tea.Quit
	case "c":
		m.clearSearch()
	case "o":
		m.preview.ToggleTools()
	case "p":
		m.preview.Toggle()
		if m.preview.Visible() {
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
	kept := m.rebuildRows(selected)
	m.closeInput()
	if kept {
		return nil
	}
	return m.selectTranscript()
}

func (m *model) settingsView() string {
	s := &m.settings
	lines := make([]string, m.height)
	lines[0] = "Settings · Session table"
	lines[m.height-1] = "Tab field · Enter save · Esc cancel"
	inputRow, infoRow := 1, 0
	if m.height >= 5 {
		for i, label := range settingsPrompts {
			lines[i+1] = label + s.draft[i]
		}
		inputRow += s.field
		if m.height > 5 {
			infoRow = 4
		}
	} else if m.height == 4 {
		infoRow = 2
	}
	if infoRow > 0 {
		switch s.field {
		case 0:
			lines[infoRow] = "Available: " + strings.Join(usecases.DefaultColumns(), ", ")
		case 1:
			lines[infoRow] = "Modes: timestamp, relative"
		case 2:
			lines[infoRow] = "Go layout: 02-01-06 or 02-01-06 15:04 (timestamp mode)"
		}
	}
	if err := s.editErr; err != nil {
		lines[infoRow] = "Could not save: " + err.Error()
	} else if s.loadErr != nil {
		lines[infoRow] = "Could not load config: " + s.loadErr.Error()
	}
	for i, line := range lines {
		if i == inputRow {
			lines[i] = s.input.View()
			continue
		}
		lines[i] = widgets.RenderRow([]widgets.Cell{{Text: line}}, m.width)
	}
	return strings.Join(lines, "\n")
}
