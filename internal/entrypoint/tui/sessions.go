package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	transcripttext "ass/internal/application/transcript"
	"ass/internal/application/usecases"
	"ass/internal/domain/entity"

	widgets "ass/pkg/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type item struct {
	ref               entity.SessionRef
	parentRef         entity.SessionRef
	title, cwd        string
	fields            [6]string
	modifiedAt        time.Time
	inspectedActivity time.Time
	size              int64
}

const sessionPollInterval = 5 * time.Minute
const previewPollInterval = 4 * time.Second

const (
	noPane = iota
	listPane
	previewPane
	dividerPane
)

type model struct {
	ctx       context.Context
	getter    usecases.SessionGetterUseCase
	inspector usecases.SessionInspectorUseCase

	items          []item
	rows           []sessionListRow
	expandedGroups map[entity.SessionRef]bool
	agentFilter    string
	selected       int
	listLoading    bool
	listErr        error
	width          int
	height         int

	preview             widgets.Preview
	split               widgets.Splitter
	previewFocused      bool
	previewReady        bool
	previewRevision     string
	previewErr          error
	inspectionID        uint64
	cancelPreview       context.CancelFunc
	cancelPreviewPoll   context.CancelFunc
	status              widgets.StatusBar
	settings            settingsState
	search              searchState
	quota               quotaState
	activityNow         time.Time
	activityTickPending bool
}

type sessionsLoaded struct {
	sessions []entity.SessionMetadata
	err      error
}

type sessionsPoll struct{}

type previewPoll struct{ id uint64 }

type sessionLoaded struct {
	id       uint64
	blocks   []widgets.Block
	count    int
	size     int64
	activity time.Time
	revision string
	updated  bool
	err      error
}

// Run opens the two-pane browser for local Codex sessions.
func Run(ctx context.Context, getter usecases.SessionGetterUseCase, inspector usecases.SessionInspectorUseCase, settings usecases.SettingsUseCase, search usecases.SessionSearchUseCase, quota usecases.QuotaGetterUseCase) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, getter, inspector, settings, search)
	m.quota.reader = quota
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

func newModel(ctx context.Context, getter usecases.SessionGetterUseCase, inspector usecases.SessionInspectorUseCase, settings usecases.SettingsUseCase, search usecases.SessionSearchUseCase) *model {
	table, err := settings.Load(ctx)
	m := &model{
		ctx: ctx, getter: getter, inspector: inspector, listLoading: true,
		width: 80, height: 24, preview: widgets.NewPreview(),
		settings:    settingsState{useCase: settings, table: table, loadErr: err},
		search:      searchState{useCase: search},
		activityNow: time.Now(),
	}
	m.resizePreview()
	m.updateStatus()
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.loadSessions(), m.nextPoll(), m.nextActivityTick())
}

func (m *model) loadSessions() tea.Cmd {
	ctx, getter := m.ctx, m.getter
	return func() tea.Msg {
		sessions, err := getter.Execute(ctx, entity.SessionSourceCodex)
		return sessionsLoaded{sessions: sessions, err: err}
	}
}

func (m *model) nextPoll() tea.Cmd {
	return pollAfter(m.ctx, sessionPollInterval, sessionsPoll{})
}

func pollAfter(ctx context.Context, interval time.Duration, msg tea.Msg) tea.Cmd {
	return func() tea.Msg {
		timer := time.NewTimer(interval)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			return msg
		}
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case quotaTick:
		if msg.id == m.quota.id {
			return m, m.loadQuota()
		}
	case quotaLoaded:
		return m, m.acceptQuota(msg)
	case activityTick:
		m.activityNow = time.Time(msg)
		m.activityTickPending = false
		return m, m.nextActivityTick()
	case searchCompleted:
		if m.search.cancel != nil && msg.id == m.search.id {
			m.search.stopScan()
			m.search.hits, m.search.err = msg.hits, msg.err
			m.reorderSearchRows()
		}
	case sessionsPoll:
		if m.listLoading {
			return m, m.nextPoll()
		}
		m.listLoading = true
		return m, tea.Batch(m.loadSessions(), m.nextPoll())
	case sessionsLoaded:
		m.listLoading = false
		m.listErr = msg.err
		if msg.err != nil {
			if m.search.waiting {
				m.search.err = msg.err
			}
			m.updateStatus()
			return m, nil
		}
		preview := m.replaceSessions(msg.sessions)
		if m.search.waiting {
			return m, tea.Batch(preview, m.startSearchScan())
		}
		return m, preview
	case previewPoll:
		if m.cancelPreviewPoll == nil || msg.id != m.inspectionID {
			return m, nil
		}
		return m, m.loadPreview()
	case sessionLoaded:
		if m.cancelPreview == nil || msg.id != m.inspectionID {
			return m, nil
		}
		m.stopInspection()
		m.previewErr = msg.err
		if msg.updated {
			if m.previewReady {
				m.preview.RefreshBlocks(msg.blocks)
			} else {
				m.preview.SetBlocks(msg.blocks)
			}
			m.previewReady = true
			m.previewRevision = msg.revision
			item := m.selectedItem()
			item.fields[4] = strconv.Itoa(msg.count)
			item.fields[5] = formatSize(msg.size)
			if msg.activity.After(item.inspectedActivity) {
				item.inspectedActivity = msg.activity
			}
		}
		return m, m.nextPreviewPoll()
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.split.EndDrag()
		m.resizePreview()
		if m.settings.mode != browseMode {
			m.resizeInput()
		}
	case tea.MouseClickMsg:
		if m.settings.mode != browseMode || msg.Button != tea.MouseLeft {
			break
		}
		m.finishDividerDrag()
		switch m.paneAt(msg.X, msg.Y) {
		case dividerPane:
			m.split.StartDrag(msg.X, m.width)
		case listPane:
			m.previewFocused = false
			if index := m.listStart() + msg.Y - 1; msg.Y >= 1 && index < len(m.rows) && index != m.selected {
				m.selected = index
				m.search.head = false
				m.keepSearchSelectionVisible()
				return m, m.selectTranscript()
			}
			m.updateStatus()
		case previewPane:
			m.previewFocused = true
			m.updateStatus()
		}
	case tea.MouseMotionMsg:
		if msg.Button == tea.MouseLeft {
			m.split.Drag(msg.X, m.width)
		}
	case tea.MouseReleaseMsg:
		if msg.Button == tea.MouseLeft || msg.Button == tea.MouseNone {
			m.split.Drag(msg.X, m.width)
			m.finishDividerDrag()
		}
	case tea.MouseWheelMsg:
		if m.settings.mode == browseMode && m.paneAt(msg.X, msg.Y) == previewPane {
			switch msg.Button {
			case tea.MouseWheelUp:
				m.preview.ScrollLines(-3)
			case tea.MouseWheelDown:
				m.preview.ScrollLines(3)
			}
		}
	case tea.KeyPressMsg:
		previous := m.selected
		key := msg.String()
		if key == "ctrl+c" {
			m.stopQuota()
			m.stopPreview()
			return m, tea.Quit
		}
		if m.settings.mode == quotaMode {
			if key == "esc" {
				m.stopQuota()
				m.closeInput()
				return m, m.loadPreview()
			}
			return m, nil
		}
		if m.settings.mode != browseMode {
			return m, m.updateInput(msg)
		}
		switch key {
		case ":":
			return m, m.openInput(commandMode, ":", "")
		case "/":
			m.search.draft = m.search.pattern
			return m, m.openInput(searchMode, "/", m.search.query)
		case "space":
			if !m.previewFocused {
				m.toggleSelectedGroup()
			}
			return m, nil
		case "up", "k", "down", "j":
			delta := 1
			if key == "up" || key == "k" {
				delta = -1
			}
			if m.previewFocused {
				m.preview.ScrollLines(delta)
			} else {
				if m.search.head && m.selected >= m.height-2 {
					m.selected = 0
				} else {
					m.selected = max(0, min(len(m.rows)-1, m.selected+delta))
				}
				m.search.head = false
			}
		case "tab", "shift+tab":
			if m.preview.Visible() {
				m.previewFocused = !m.previewFocused
				m.updateStatus()
			}
		case "pgup":
			m.preview.ScrollPages(-1)
		case "pgdown":
			m.preview.ScrollPages(1)
		}
		if m.selected != previous {
			m.keepSearchSelectionVisible()
			return m, m.selectTranscript()
		}
	default:
		if m.settings.mode != browseMode {
			return m, m.updateInput(msg)
		}
	}
	return m, nil
}

func (m *model) replaceSessions(sessions []entity.SessionMetadata) tea.Cmd {
	var selectedRef entity.SessionRef
	if len(m.rows) != 0 {
		selectedRef = m.selectedItem().ref
	}
	previous := make(map[entity.SessionRef]item, len(m.items))
	for _, row := range m.items {
		previous[row.ref] = row
	}
	m.items = make([]item, len(sessions))
	refresh := false
	for i, session := range sessions {
		row := sessionRow(session)
		old, found := previous[row.ref]
		unchanged := found && old.size == row.size && old.modifiedAt.Equal(row.modifiedAt)
		if unchanged || (found && row.ref == selectedRef && m.previewReady) {
			row.fields[4] = old.fields[4]
			row.inspectedActivity = old.inspectedActivity
		}
		if row.ref == selectedRef {
			refresh = !unchanged || m.previewErr != nil
		}
		m.items[i] = row
	}
	if m.rebuildRows(selectedRef) {
		m.updateStatus()
		if refresh {
			return m.loadPreview()
		}
		return nil
	}
	return m.selectTranscript()
}

func (m *model) paneAt(x, y int) int {
	if m.width < 24 || m.height < 3 || x < 0 || x >= m.width || y < 0 || y >= m.height-1 {
		return noPane
	}
	if !m.preview.Visible() {
		return listPane
	}
	left, right := m.split.Widths(m.width)
	if x < left {
		return listPane
	}
	if x >= m.width-right {
		return previewPane
	}
	return dividerPane
}

func (m *model) listStart() int {
	if m.search.head {
		return 0
	}
	visible := max(1, m.height-2)
	return min(max(0, m.selected-visible/2), max(0, len(m.rows)-visible))
}

func (m *model) stopInspection() {
	if m.cancelPreview != nil {
		m.cancelPreview()
		m.cancelPreview = nil
	}
}

func (m *model) stopPreviewPoll() {
	if m.cancelPreviewPoll != nil {
		m.cancelPreviewPoll()
		m.cancelPreviewPoll = nil
	}
}

func (m *model) stopPreview() {
	m.stopInspection()
	m.stopPreviewPoll()
}

func (m *model) nextPreviewPoll() tea.Cmd {
	if len(m.rows) == 0 || !m.preview.Visible() || m.settings.mode == quotaMode {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelPreviewPoll = cancel
	return pollAfter(ctx, previewPollInterval, previewPoll{id: m.inspectionID})
}

func (m *model) selectTranscript() tea.Cmd {
	m.stopPreview()
	m.previewReady = false
	m.previewRevision = ""
	m.previewErr = nil
	m.preview.SetBlocks(nil)
	m.updateStatus()
	return m.loadPreview()
}

func (m *model) loadPreview() tea.Cmd {
	if len(m.rows) == 0 || !m.preview.Visible() || m.cancelPreview != nil || m.settings.mode == quotaMode {
		return nil
	}
	m.stopPreviewPoll()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelPreview = cancel
	m.previewErr = nil
	m.inspectionID++
	id, ref, inspector := m.inspectionID, m.selectedItem().ref, m.inspector
	ready, revision := m.previewReady, m.previewRevision
	return func() tea.Msg {
		result := sessionLoaded{id: id}
		if result.err = ctx.Err(); result.err != nil {
			return result
		}
		var session *entity.SessionInspection
		if ready {
			session, result.err = inspector.Refresh(ctx, ref, revision)
		} else {
			var initial entity.SessionInspection
			initial, result.err = inspector.Execute(ctx, ref)
			session = &initial
		}
		if result.err == nil && session != nil && ctx.Err() == nil {
			result.updated = true
			result.blocks, result.count = transcriptBlocks(session.Entries)
			result.size = session.Metadata.SizeBytes
			result.activity = sessionActivity(session.Metadata)
			result.revision = session.Revision
		}
		return result
	}
}

func sessionRow(metadata entity.SessionMetadata) item {
	agent := string(metadata.Ref.Source)
	if metadata.Ref.Source == entity.SessionSourceCodex {
		agent = "Codex"
	}
	project := "—"
	if metadata.CWD != "" {
		project = filepath.Base(metadata.CWD)
	}
	title := metadata.Title
	if strings.TrimSpace(title) == "" {
		title = "No prompt"
	}
	if metadata.IsSubagent {
		title = "[s] " + title
	}
	return item{ref: metadata.Ref, parentRef: metadata.ParentRef, title: metadata.Title, cwd: metadata.CWD, modifiedAt: sessionActivity(metadata), size: metadata.SizeBytes,
		fields: [6]string{agent, title, "", project, "—", formatSize(metadata.SizeBytes)}}
}

func formatSize(size int64) string {
	switch {
	case size <= 0:
		return "—"
	case size < 1<<10:
		return fmt.Sprintf("%d B", size)
	case size < 1<<20:
		return fmt.Sprintf("%.0f KiB", float64(size)/(1<<10))
	case size < 1<<30:
		return fmt.Sprintf("%.0f MiB", float64(size)/(1<<20))
	default:
		return fmt.Sprintf("%.0f GiB", float64(size)/(1<<30))
	}
}

func transcriptBlocks(entries []entity.SessionEntry) ([]widgets.Block, int) {
	blocks := make([]widgets.Block, 0, len(entries))
	names := make(map[string]string)
	count := 0
	for _, entry := range entries {
		block := widgets.Block{Body: entry.Text}
		if !entry.Timestamp.IsZero() {
			block.Timestamp = entry.Timestamp.Local().Format("15:04")
		}
		switch entry.Kind {
		case entity.SessionEntryMessage:
			text, visible := transcripttext.MessageText(entry)
			if !visible {
				continue
			}
			block.Body = text
			block.Kind = widgets.BlockAgent
			if entry.Role == "user" {
				block.Kind = widgets.BlockUser
			}
			count++
		case entity.SessionEntryToolCall:
			block.Kind, block.Label = widgets.BlockTool, entry.ToolName
			if entry.CallID != "" {
				names[entry.CallID] = entry.ToolName
			}
		case entity.SessionEntryToolResult:
			block.Kind, block.Label = widgets.BlockTool, "result"
			if name := names[entry.CallID]; name != "" {
				block.Label = name + " result"
			}
		default:
			continue
		}
		if block.Kind == widgets.BlockTool && emptyToolPayload(block.Body) {
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks, count
}

func emptyToolPayload(body string) bool {
	body = strings.TrimSpace(body)
	if body == "" || body == "null" {
		return true
	}
	first, last := body[0], body[len(body)-1]
	return (first == '{' && last == '}' || first == '[' && last == ']') && strings.TrimSpace(body[1:len(body)-1]) == ""
}

func (m *model) resizePreview() {
	_, right := m.split.Widths(m.width)
	m.preview.Resize(right, m.height-2)
}

func (m *model) finishDividerDrag() {
	if m.split.EndDrag() {
		// Reflow Markdown once on drop instead of rendering the whole transcript on every mouse move.
		m.resizePreview()
	}
}

func (m *model) updateStatus() {
	state := "Preview off"
	if m.preview.Visible() {
		state = "Preview on"
	}
	focus := "list"
	if m.previewFocused {
		focus = "preview"
	}
	if m.listErr != nil && len(m.items) != 0 {
		state += " · refresh failed"
	}
	segments := []widgets.Cell{
		{Text: fmt.Sprintf("%d/%d", min(m.selected+1, len(m.rows)), len(m.rows)), Foreground: lipgloss.Color("255"), Background: lipgloss.Color("25")},
		{Text: state + " · focus: " + focus, Foreground: lipgloss.Color("255"), Background: lipgloss.Color("238")},
	}
	if m.agentFilter != "" {
		segments = append(segments, widgets.Cell{Text: "Agent: " + m.agentFilter})
	}
	if search := m.search.status(); search != "" {
		segments = append(segments, widgets.Cell{Text: search})
	}
	if m.settings.editErr != nil && m.settings.mode == browseMode {
		segments = append(segments, widgets.Cell{Text: m.settings.editErr.Error()})
	} else if m.settings.loadErr != nil {
		segments = append(segments, widgets.Cell{Text: "Config load failed"})
	}
	m.status.SetSegments(segments)
}

func (m *model) View() tea.View {
	view := tea.NewView("")
	view.AltScreen = true
	if m.width < 24 || m.height < 3 {
		content := "Resize terminal"
		if m.settings.mode == commandMode || m.settings.mode == searchMode {
			content = m.settings.input.View()
		}
		view.SetContent(ansi.Truncate(content, m.width, ""))
		return view
	}
	if m.settings.mode == settingsMode {
		view.SetContent(m.settingsView())
		return view
	}
	if m.settings.mode == quotaMode {
		view.SetContent(m.quotaView())
		return view
	}
	view.MouseMode = tea.MouseModeCellMotion

	rows := m.height - 1
	leftWidth, rightWidth := m.width, 0
	if m.preview.Visible() {
		leftWidth, rightWidth = m.split.Widths(m.width)
	}
	left := make([]string, rows)
	columns := m.settings.table.Columns
	if leftWidth < 48 && len(columns) > 2 {
		columns = columns[:2]
	}
	start := m.listStart()
	end := min(len(m.rows), start+rows-1)
	dates, dateWidth := m.activityCells(columns, start, end)
	left[0] = listRow([6]string{"AGENT", "SESSION", "DATE", "PROJECT", "MSGS", "SIZE"}, columns, leftWidth, dateWidth, false, "")
	switch {
	case m.listLoading && len(m.items) == 0:
		left[1] = "Loading sessions…"
	case m.listErr != nil && len(m.items) == 0:
		left[1] = widgets.RenderRow([]widgets.Cell{{Text: "Could not load sessions: " + m.listErr.Error()}}, leftWidth)
	case m.agentFilter != "" && len(m.rows) == 0:
		left[1] = "No matching sessions"
	case len(m.items) == 0:
		left[1] = "No sessions"
	}
	for i := start; i < end; i++ {
		row := m.rows[i]
		item := m.items[row.index]
		fields := item.fields
		if dates != nil {
			fields[2] = dates[i-start]
		}
		title, marker := row.decorateTitle(fields[1], leftWidth)
		fields[1] = title
		left[i-start+1] = listRow(fields, columns, leftWidth, dateWidth, i == m.selected, marker)
	}
	body := strings.Join(left, "\n")
	if m.preview.Visible() {
		content := m.preview.View()
		if !m.previewReady {
			if m.cancelPreview != nil {
				content = "Loading transcript…"
			} else if m.previewErr != nil {
				content = widgets.RenderRow([]widgets.Cell{{Text: "Could not read transcript: " + m.previewErr.Error()}}, rightWidth)
			}
		}
		body = m.split.Render(left, "PREVIEW\n"+content, m.width, rows)
	}
	footer := m.status.View(m.width)
	if m.settings.mode == commandMode || m.settings.mode == searchMode {
		footer = m.settings.input.View()
	}
	view.SetContent(body + "\n" + footer)
	return view
}

var columnIndexes = map[string]int{"agent": 0, "session": 1, "date": 2, "project": 3, "msgs": 4, "size": 5}

func listRow(fields [6]string, columns []string, width, dateWidth int, selected bool, marker string) string {
	available := [...]widgets.Cell{
		{Text: fields[0], Width: 6, Foreground: lipgloss.Color("39")},
		{Text: fields[1]},
		{Text: fields[2], Width: dateWidth},
		{Text: fields[3], Width: 9, Foreground: lipgloss.Color("150")},
		{Text: fields[4], Width: 4},
		{Text: fields[5], Width: 6},
	}
	cells := make([]widgets.Cell, 1, 1+len(columns))
	cells[0].Width = 1
	remaining := width - len(columns) - cells[0].Width
	session, date := 0, 0
	for _, column := range columns {
		cell := available[columnIndexes[column]]
		if column == "session" {
			session = len(cells)
		} else if column == "date" {
			date = len(cells)
		}
		cells = append(cells, cell)
		remaining -= cell.Width
	}
	if date > 0 {
		reserve := 0
		if session > 0 {
			reserve = min(8, width/4)
		}
		fit := min(dateWidth, max(1, dateWidth+remaining-reserve))
		cells[date].Width = fit
		remaining += dateWidth - fit
	}
	if session > 0 {
		cells[session].Width = max(1, remaining)
	} else {
		cells[0].Text = marker
	}
	if selected {
		if cells[0].Text == "" {
			cells[0].Text = ">"
		}
		if len(cells) > 1 {
			highlight := &cells[max(1, session)]
			highlight.Foreground = lipgloss.Color("255")
			highlight.Background = lipgloss.Color("25")
		}
	}
	return widgets.RenderRow(cells, width)
}
