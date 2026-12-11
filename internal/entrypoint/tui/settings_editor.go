package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type settingsKind int

const (
	settingHeading settingsKind = iota
	settingReadOnly
	settingColumns
	settingDateMode
	settingDateFormat
	settingQuotaWidget
	settingNativeWidget
	settingOpenRouterKey
	settingBinary
	settingHistory
)

type settingsRow struct {
	kind                settingsKind
	label, value, input string
	source              entity.SessionSource
}

func (r settingsRow) editable() bool { return r.kind >= settingColumns }

func (m *model) settingsRows() []settingsRow {
	table := m.settings.table
	columns, _ := json.Marshal(table.Columns)
	quota := "Off"
	if table.QuotaWidget {
		quota = "On"
	}
	rows := []settingsRow{
		{},
		{label: "Session table"},
		{kind: settingColumns, label: "Columns", value: strings.Join(table.Columns, ", "), input: string(columns)},
		{kind: settingDateMode, label: "Date mode", value: string(table.DateMode), input: string(table.DateMode)},
		{kind: settingDateFormat, label: "Date format", value: table.DateFormat, input: table.DateFormat},
		{kind: settingQuotaWidget, label: "Quota widget", value: quota, input: strconv.FormatBool(table.QuotaWidget)},
	}
	if s := &m.settings; s.syncNativeWidget != nil {
		value := "Off"
		if s.nativeWidgetEnabled {
			value = "On"
		}
		rows = append(rows, settingsRow{}, settingsRow{label: "macOS"},
			settingsRow{kind: settingNativeWidget, label: "macOS widget", value: value, input: strconv.FormatBool(s.nativeWidgetEnabled)})
	}
	if s := &m.settings; s.openRouterKeys != nil {
		value := "Not configured"
		switch {
		case s.openRouterUnreadable:
			value = "Cannot read saved key"
		case s.openRouterStatus.Source == ports.OpenRouterKeySaved:
			value = "Saved locally"
		case s.openRouterStatus.Source == ports.OpenRouterKeyEnvironment:
			value = "Environment"
		}
		if !s.openRouterUnreadable && s.openRouterStatus.Kind != entity.OpenRouterKeyNone {
			value += " · " + openRouterKeyLabel(s.openRouterStatus.Kind)
		}
		rows = append(rows, settingsRow{}, settingsRow{label: "OpenRouter"},
			settingsRow{kind: settingOpenRouterKey, label: "API key", value: value})
	}
	p := &m.providers
	if p.useCase == nil {
		return rows
	}
	for _, source := range m.sessionSources {
		if !source.HasProviderSettings() {
			continue
		}
		name := m.agentName(source)
		if source == entity.SessionSourceCodex {
			name += " CLI"
		}
		rows = append(rows, settingsRow{}, settingsRow{label: name})
		paths := p.saved[source]
		in, checked := p.installations[source]
		if source != entity.SessionSourceAntigravity {
			version := "Checking…"
			switch {
			case p.err != nil || checked && in.BinaryError != "":
				version = "—"
			case checked && in.Version == "":
				version = "Version unavailable"
			case checked:
				version = in.Version
			}
			rows = append(rows,
				settingsRow{kind: settingBinary, label: "Binary", value: settingPath(paths.Binary, in.Binary, in.BinaryError, checked), input: paths.Binary, source: source},
				settingsRow{kind: settingReadOnly, label: "Version", value: version, source: source},
			)
		}
		rows = append(rows, settingsRow{kind: settingHistory, label: "Sessions path", value: settingPath(paths.SessionsPath, in.SessionsPath, in.HistoryError, checked), input: paths.SessionsPath, source: source})
	}
	return rows
}

func openRouterKeyLabel(kind entity.OpenRouterKeyKind) string {
	if kind == entity.OpenRouterManagementKey {
		return "Management API key"
	}
	return "API key"
}

func settingPath(manual, effective, issue string, checked bool) string {
	if !checked {
		if manual != "" {
			return manual + "  ·  Manual"
		}
		return "Auto"
	}
	if issue != "" {
		if effective != "" {
			return issue + "  ·  " + effective
		}
		return issue
	}
	mode := "Auto"
	if manual != "" {
		mode = "Manual"
	}
	return effective + "  ·  " + mode
}

func (m *model) openSettings() tea.Cmd {
	m.stopPreview()
	m.finishDividerDrag()
	s := &m.settings
	s.mode, s.selected, s.editing, s.editErr = settingsMode, 2, false, nil
	s.input.Blur()
	if s.syncNativeWidget != nil {
		s.nativeWidgetEnabled, s.nativeWidgetErr = s.useCase.WidgetEnabled(m.ctx)
	}
	m.refreshOpenRouterKeyStatus()
	return m.loadProviderSettings()
}

func (m *model) refreshOpenRouterKeyStatus() {
	s := &m.settings
	if s.openRouterKeys != nil {
		status, err := s.openRouterKeys.Status(m.ctx)
		s.openRouterStatus, s.openRouterUnreadable = status, err != nil
	}
}

func (m *model) closeSettingsEditor() {
	m.settings.editing = false
	m.settings.editErr = nil
	m.settings.input.Blur()
	m.settings.input.Reset()
}

func (m *model) updateSettings(msg tea.Msg) tea.Cmd {
	s := &m.settings
	if m.providers.saving {
		return nil
	}
	if s.editing {
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				m.closeSettingsEditor()
				return nil
			case "tab", "shift+tab":
				if m.settingsRows()[s.selected].kind == settingOpenRouterKey {
					if s.openRouterDraftKind == entity.OpenRouterManagementKey {
						s.openRouterDraftKind = entity.OpenRouterAPIKey
					} else {
						s.openRouterDraftKind = entity.OpenRouterManagementKey
					}
					s.editErr = nil
					return nil
				}
			case "enter":
				row := m.settingsRows()[s.selected]
				if row.kind == settingOpenRouterKey {
					status, reader, err := s.openRouterKeys.Save(m.ctx, s.openRouterDraftKind, s.input.Value())
					if err != nil {
						s.editErr = err
						return nil
					}
					s.openRouterStatus, s.openRouterUnreadable = status, false
					m.replaceOpenRouterFunds(reader)
					m.closeSettingsEditor()
					return nil
				}
				if row.source != "" {
					return m.saveProviderSetting(row, s.input.Value())
				}
				if row.kind == settingNativeWidget {
					return m.saveNativeWidget(s.input.Value())
				}
				return m.saveTableSetting(row.kind, s.input.Value())
			}
		}
		before := s.input.Value()
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		if before != s.input.Value() {
			s.editErr = nil
		}
		return cmd
	}
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			m.providers.stopRead()
			m.closeInput()
			return m.loadPreview()
		case "f5":
			m.refreshOpenRouterKeyStatus()
			return m.loadProviderSettings()
		case "up", "k", "shift+tab":
			m.moveSetting(-1)
		case "down", "j", "tab":
			m.moveSetting(1)
		case "enter":
			row := m.settingsRows()[s.selected]
			if row.source == "" || m.providers.ready {
				s.editing = true
				cmd := m.openInput(settingsMode, "", row.input)
				if row.kind == settingOpenRouterKey {
					s.input.EchoMode = textinput.EchoPassword
					s.openRouterDraftKind = s.openRouterStatus.Kind
					if s.openRouterDraftKind == entity.OpenRouterKeyNone {
						s.openRouterDraftKind = entity.OpenRouterAPIKey
					}
				}
				return cmd
			}
		}
	}
	return nil
}

func (m *model) moveSetting(delta int) {
	s := &m.settings
	rows := m.settingsRows()
	for i := s.selected + delta; i >= 0 && i < len(rows); i += delta {
		if rows[i].editable() {
			s.selected = i
			return
		}
	}
}

func (m *model) saveNativeWidget(value string) tea.Cmd {
	s := &m.settings
	enabled, err := strconv.ParseBool(strings.TrimSpace(value))
	if err != nil {
		s.editErr = fmt.Errorf("macOS widget must be true or false")
		return nil
	}
	if err := s.useCase.SaveWidgetEnabled(m.ctx, enabled); err != nil {
		s.editErr = err
		return nil
	}
	s.nativeWidgetEnabled = enabled
	m.closeSettingsEditor()
	return m.syncNativeWidget()
}

func (m *model) saveTableSetting(kind settingsKind, value string) tea.Cmd {
	s := &m.settings
	table := s.table
	switch kind {
	case settingColumns:
		// Decode into a new slice so a rejected edit cannot change the active columns.
		var columns []string
		if err := json.Unmarshal([]byte(value), &columns); err != nil {
			s.editErr = fmt.Errorf("expected an array of quoted column names: %w", err)
			return nil
		}
		table.Columns = columns
	case settingDateMode:
		table.DateMode = entity.DateMode(strings.TrimSpace(value))
	case settingDateFormat:
		table.DateFormat = value
	case settingQuotaWidget:
		var err error
		table.QuotaWidget, err = strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			s.editErr = fmt.Errorf("quota widget must be true or false")
			return nil
		}
	}
	if err := s.useCase.Save(m.ctx, table); err != nil {
		s.editErr = err
		return nil
	}
	widgetChanged := s.table.QuotaWidget != table.QuotaWidget
	s.table, s.loadErr = table, nil
	m.closeSettingsEditor()
	m.activityNow = time.Now()
	if widgetChanged {
		return tea.Batch(m.nextActivityTick(), m.syncQuotaWidget())
	}
	return m.nextActivityTick()
}

func (m *model) settingsView() string {
	s := &m.settings
	muted, text, value, accent := lipgloss.Color("244"), lipgloss.Color("252"), lipgloss.Color("222"), lipgloss.Color("183")
	row := func(line string) string { return widgets.RenderRow([]widgets.Cell{{Text: line}}, m.width) }
	title := "Settings"
	if m.providers.restartRequired {
		title = "restart required · " + title
	}
	footer := "↑↓ Navigate · Enter Edit · Esc Close"
	if m.providers.useCase != nil {
		footer += " · F5 Recheck"
	}
	if s.loadErr != nil && m.providers.err == nil {
		footer = "Could not load config: " + s.loadErr.Error()
	} else if m.providers.err != nil {
		footer = "Could not load providers: " + m.providers.err.Error()
	}
	lines := make([]string, m.height)
	lines[0] = lipgloss.NewStyle().Bold(true).Foreground(accent).Render(row(title))
	lines[m.height-1] = lipgloss.NewStyle().Foreground(muted).Render(row(footer))
	rows := m.settingsRows()
	body := m.height - 2
	start := min(max(0, s.selected-body+1), max(0, len(rows)-body))
	for i, r := range rows[start:min(len(rows), start+body)] {
		if r.kind == settingHeading {
			lines[i+1] = lipgloss.NewStyle().Bold(true).Foreground(muted).Render(row(r.label))
			continue
		}
		marker, labelColor, valueColor := "  ", text, value
		if start+i == s.selected {
			marker, labelColor, valueColor = "› ", accent, accent
		} else if !r.editable() {
			valueColor = muted
		}
		lines[i+1] = widgets.RenderRow([]widgets.Cell{
			{Text: marker + r.label, Width: min(25, max(10, m.width/3)), Foreground: labelColor},
			{Text: r.value, Foreground: valueColor},
		}, m.width)
	}
	background := strings.Join(lines, "\n")
	if !s.editing {
		return background
	}
	return m.settingsEditorView(background, rows[s.selected])
}

func (m *model) settingsEditWidth() int { return min(76, max(1, m.width-6)) }

func (m *model) settingsEditorView(background string, field settingsRow) string {
	s := &m.settings
	width := m.settingsEditWidth()
	label := "Edit: " + field.label
	if field.source != "" {
		label += " · " + m.agentName(field.source)
	} else if field.kind == settingOpenRouterKey {
		label = "Type: " + openRouterKeyLabel(s.openRouterDraftKind) + " · Tab switch"
	}
	note := "Enter Save · Esc Cancel"
	if m.providers.saving {
		note = "Saving…"
	} else if s.editErr != nil {
		note = "Could not save: " + s.editErr.Error()
	} else if field.source != "" {
		note += " · Blank = Auto"
	} else if field.kind == settingOpenRouterKey {
		note += " · Blank = remove saved key"
	}
	lines := []string{
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("183")).Render(widgets.RenderRow([]widgets.Cell{{Text: label}}, width)),
		s.input.View(),
	}
	if m.height >= 7 && s.editErr == nil && !m.providers.saving {
		var hint string
		switch field.kind {
		case settingColumns:
			hint = "JSON array · Available: " + strings.Join(usecases.DefaultColumns(), ", ")
		case settingDateMode:
			hint = "Modes: timestamp, relative"
		case settingDateFormat:
			hint = "Go layout: 02-01-06 or 02-01-06 15:04"
		case settingQuotaWidget:
			hint = "true or false · show quota for recently active agents"
		case settingNativeWidget:
			hint = "true or false · auto-start the macOS menu bar widget"
		}
		if hint != "" {
			lines = append(lines, widgets.RenderRow([]widgets.Cell{{Text: hint, Foreground: lipgloss.Color("244")}}, width))
		}
	}
	lines = append(lines, widgets.RenderRow([]widgets.Cell{{Text: note}}, width))
	content := strings.Join(lines, "\n")
	if m.height < 6 {
		return content + strings.Repeat("\n", m.height-3)
	}
	return widgets.RenderPopupWithBorder(background, lipgloss.NewStyle().Width(width).Render(content), m.width, m.height, lipgloss.Color("183"))
}
