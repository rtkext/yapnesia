package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	transcripttext "yapnesia/internal/application/transcript"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	widgets "yapnesia/pkg/tui"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	columnAgent = iota
	columnSession
	columnDate
	columnProject
	columnMessages
	columnSize
	columnCount
)

type item struct {
	ref               entity.SessionRef
	parentRef         entity.SessionRef
	isSubagent        bool
	title, cwd        string
	fields            [columnCount]string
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
	ctx            context.Context
	getter         usecases.SessionGetterUseCase
	inspector      usecases.SessionInspectorUseCase
	sessionSources []entity.SessionSource
	brands         map[entity.SessionSource]entity.AgentBrand
	index          sessionIndex
	indexState     indexState

	items             []item
	rows              []sessionListRow
	expandedGroups    map[entity.SessionRef]bool
	agentFilter       string
	agentWidth        int
	selected          int
	listTop           int // Zero centers the selection; otherwise the first visible row plus one.
	listLoading       bool
	catalogGeneration uint64
	listErr           error
	width             int
	height            int

	preview             widgets.Preview
	split               widgets.Splitter
	previewFocused      bool
	pendingG            bool
	previewReady        bool
	previewRevision     string
	previewErr          error
	inspectionID        uint64
	cancelPreview       context.CancelFunc
	cancelPreviewPoll   context.CancelFunc
	status              widgets.StatusBar
	settings            settingsState
	help                viewport.Model
	providers           providerSettingsState
	search              searchState
	quota               quotaState
	stats               statsState
	resume              resumeState
	deletion            deletionState
	links               previewLinksState
	related             relatedState
	episode             episodeState
	activityNow         time.Time
	activityTickPending bool
}

type sessionsLoaded struct {
	sessions                      []entity.SessionMetadata
	err                           error
	generation                    uint64
	indexed, warm, indexCompleted bool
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

type RunOptions struct {
	Getter           usecases.SessionGetterUseCase
	Inspector        usecases.SessionInspectorUseCase
	Settings         usecases.SettingsUseCase
	Search           usecases.SessionSearchUseCase
	QuotaProviders   []ports.QuotaProvider
	OpenRouterFunds  ports.OpenRouterFundsRepository
	OpenRouterKeys   ports.OpenRouterKeySettings
	Links            usecases.PreviewLinkUseCase
	Activity         usecases.SessionActivityUseCase
	Brands           []entity.AgentBrand
	SessionSources   []entity.SessionSource
	Stats            usecases.TokenUsageUseCase
	Resume           usecases.ResumeUseCase
	Deletion         usecases.DeleteSessionUseCase
	Index            sessionIndex
	ProviderSettings providerSettings
	PrepareResume    func(entity.ResumeCommand) (func() error, error)
	SyncNativeWidget func(context.Context) error
}

// Run opens the session browser and returns an optional CLI launch after terminal cleanup.
func Run(ctx context.Context, opts RunOptions) (func() error, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, opts)
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return m.resume.launch, err
}

func newModel(ctx context.Context, opts RunOptions) *model {
	table, err := opts.Settings.Load(ctx)
	m := &model{
		ctx: ctx, getter: opts.Getter, inspector: opts.Inspector, listLoading: true,
		sessionSources: slices.Clone(opts.SessionSources),
		width:          80, height: 24, preview: widgets.NewPreview(),
		settings:    settingsState{useCase: opts.Settings, table: table, loadErr: err, openRouterKeys: opts.OpenRouterKeys},
		search:      searchState{useCase: opts.Search},
		activityNow: time.Now(),
		index:       opts.Index,
		brands:      make(map[entity.SessionSource]entity.AgentBrand, len(opts.Brands)),
	}
	m.quota.providers = slices.Clone(opts.QuotaProviders)
	m.settings.syncNativeWidget = opts.SyncNativeWidget
	m.quota.fundsReader, m.quota.active = opts.OpenRouterFunds, opts.Activity.Active
	for _, brand := range opts.Brands {
		m.brands[brand.Source] = brand
		m.quota.icons.Register(string(brand.Source), brand.LogoPNG)
	}
	m.links.opener = opts.Links
	m.stats.reader = opts.Stats
	m.providers.useCase = opts.ProviderSettings
	m.resume.useCase, m.resume.prepare = opts.Resume, opts.PrepareResume
	m.deletion.useCase = opts.Deletion
	if !table.PreviewVisible {
		m.preview.Toggle()
	}
	m.resizePreview()
	m.updateStatus()
	return m
}

func (m *model) Init() tea.Cmd {
	if m.index != nil {
		return tea.Batch(m.loadIndexedCatalog(warmCatalogLimit), m.startIndexStep(), m.nextPoll(), m.nextActivityTick(), m.syncQuotaWidget(), m.syncNativeWidget())
	}
	return tea.Batch(m.loadSessions(), m.nextPoll(), m.nextActivityTick(), m.syncQuotaWidget(), m.syncNativeWidget())
}

func (m *model) loadSessions() tea.Cmd {
	ctx, getter, sources, generation := m.ctx, m.getter, m.sessionSources, m.catalogGeneration
	return func() tea.Msg {
		var all []entity.SessionMetadata
		var issues error
		for _, source := range sources {
			rows, err := getter.Execute(ctx, source)
			all = append(all, rows...)
			issues = errors.Join(issues, err)
		}
		slices.SortStableFunc(all, func(a, b entity.SessionMetadata) int { return sessionActivity(b).Compare(sessionActivity(a)) })
		return sessionsLoaded{sessions: all, err: issues, generation: generation}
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
	if cmd := m.quota.icons.Update(msg); cmd != nil {
		return m, cmd
	}
	switch msg := msg.(type) {
	case nativeWidgetSynced:
		m.settings.nativeWidgetErr = msg.err
		m.updateStatus()
		return m, nil
	case providerSettingsLoaded:
		return m, m.acceptProviderSettings(msg)
	case providerInspected:
		m.providers.acceptInspection(msg)
		return m, nil
	case providerSettingsSaved:
		return m, m.acceptProviderSave(msg)
	case previewLinkOpened:
		m.applyPreviewLink(msg)
	case relatedLoaded:
		return m, m.acceptRelated(msg)
	case episodeSearchLoaded:
		return m, m.acceptEpisodeSearch(msg)
	case episodeOpened:
		m.acceptEpisodeOpen(msg)
		return m, nil
	case quotaTick:
		if msg.id == m.quota.id {
			return m, m.loadQuota()
		}
	case statsLoaded:
		m.acceptStats(msg)
		return m, m.scheduleIndexRefresh()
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
			return m, m.scheduleIndexRefresh()
		}
	case indexStepCompleted:
		return m, m.acceptIndexStep(msg)
	case indexRefresh:
		return m, m.refreshIndexViews()
	case indexForgotten:
		return m, m.acceptIndexForget(msg)
	case sessionsPoll:
		if m.index != nil {
			// Reload the shared cache even if our own pass finds no writes.
			m.indexState.catalogDirty = true
			m.indexState.statsDirty = m.settings.mode == statsMode
			return m, tea.Batch(m.startIndexStep(), m.nextPoll(), m.scheduleIndexRefresh())
		}
		if m.listLoading {
			return m, m.nextPoll()
		}
		m.listLoading = true
		return m, tea.Batch(m.loadSessions(), m.nextPoll())
	case sessionsLoaded:
		if msg.indexed {
			return m, m.acceptIndexedCatalog(msg)
		}
		if msg.generation != m.catalogGeneration {
			return m, nil
		}
		m.listLoading = false
		preview := m.applyCatalog(msg)
		if m.search.waiting && (msg.err == nil || len(msg.sessions) != 0) {
			return m, tea.Batch(preview, m.startSearchScan())
		}
		return m, preview
	case sessionDeleted:
		return m, m.acceptDeletion(msg)
	case previewPoll:
		if m.cancelPreviewPoll == nil || msg.id != m.inspectionID {
			return m, nil
		}
		return m, m.inspectPreview(true)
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
			item.fields[columnMessages] = strconv.Itoa(msg.count)
			item.fields[columnSize] = formatSize(msg.size)
			if msg.activity.After(item.inspectedActivity) {
				item.inspectedActivity = msg.activity
			}
		}
		return m, m.nextPreviewPoll()
	case tea.WindowSizeMsg:
		previewWasVisible := m.previewOnScreen()
		m.width, m.height = msg.Width, msg.Height
		m.split.EndDrag()
		m.resizePreview()
		if m.links.path != "" {
			left, _ := m.split.Widths(m.width)
			m.links.file.Resize(left, m.height-2)
		}
		if m.settings.mode == statsMode && m.stats.picker != nil {
			m.stats.picker.Resize(m.statsWidth())
		} else if m.settings.mode == relatedMode && m.related.picker != nil {
			m.related.picker.Resize(m.relatedWidth())
		} else if m.settings.mode == episodeMode {
			m.resizeEpisodeSearch()
		} else if m.settings.mode == helpMode {
			m.resizeHelp()
		} else if m.settings.mode != browseMode {
			m.resizeInput()
		}
		if !m.previewOnScreen() {
			m.stopPreview()
		} else if !previewWasVisible {
			return m, m.loadPreview()
		}
	case tea.MouseClickMsg:
		m.pendingG = false
		if m.settings.mode == episodeMode && msg.Button == tea.MouseLeft {
			return m, m.clickEpisodeSearch(msg.Y)
		}
		if m.settings.mode != browseMode || msg.Button != tea.MouseLeft {
			break
		}
		m.finishDividerDrag()
		m.preview.ClearSelection()
		switch m.paneAt(msg.X, msg.Y) {
		case dividerPane:
			m.split.StartDrag(msg.X, m.width)
		case listPane:
			m.previewFocused = false
			if index := m.listStart() + msg.Y - 1; msg.Y >= 1 && index < len(m.rows) && index != m.selected {
				m.selected = index
				m.listTop = 0
				m.keepSearchSelectionVisible()
				return m, m.selectTranscript()
			}
			m.updateStatus()
		case previewPane:
			m.previewFocused = true
			if m.previewReady && len(m.rows) > 0 {
				m.preview.BeginSelection(m.previewCell(msg.Mouse()))
			}
			m.updateStatus()
		}
	case tea.MouseMotionMsg:
		if m.settings.mode != helpMode && msg.Button == tea.MouseLeft {
			m.split.Drag(msg.X, m.width)
			m.preview.ExtendSelection(m.previewCell(msg.Mouse()))
		}
	case tea.MouseReleaseMsg:
		if m.settings.mode != helpMode && (msg.Button == tea.MouseLeft || msg.Button == tea.MouseNone) {
			m.split.Drag(msg.X, m.width)
			m.finishDividerDrag()
			x, y := m.previewCell(msg.Mouse())
			if m.preview.EndSelection(x, y) && m.settings.mode == browseMode {
				if target := m.preview.LinkAt(x, y); target != "" {
					m.enterPreviewLinks([]widgets.Link{{Target: target}})
					return m, m.openSelectedPreviewLink()
				}
			}
		}
	case tea.MouseWheelMsg:
		m.pendingG = false
		if m.settings.mode == helpMode {
			return m, m.updateHelp(msg)
		}
		delta := 0
		switch msg.Button {
		case tea.MouseWheelUp:
			delta = -3
		case tea.MouseWheelDown:
			delta = 3
		}
		if m.settings.mode == episodeMode {
			return m, m.scrollEpisodeSearch(msg.Y, delta)
		}
		pane := m.paneAt(msg.X, msg.Y)
		if pane == previewPane && (m.settings.mode == browseMode || m.settings.mode == previewLinksMode) {
			m.preview.ScrollLines(delta)
		} else if pane == listPane && m.settings.mode == browseMode {
			m.scrollSessionList(delta)
		} else if pane == listPane && m.settings.mode == previewLinksMode && m.links.path != "" {
			m.links.file.ScrollLines(delta)
		}
	case tea.KeyPressMsg:
		previous := m.selected
		key := msg.String()
		if m.settings.mode == browseMode || (m.settings.mode == previewLinksMode && m.links.path != "") {
			switch key {
			case "g":
				if !m.pendingG {
					m.pendingG = true
					return m, nil
				}
				key = "gg"
			case "shift+g":
				key = "G"
			}
		}
		m.pendingG = false
		if key == "ctrl+c" {
			if m.deletion.running || m.providers.saving {
				return m, nil
			}
			return m, m.quit()
		}
		if m.settings.mode == helpMode {
			return m, m.updateHelp(msg)
		}
		if m.settings.mode == statsMode {
			return m, m.updateStats(msg)
		}
		if m.settings.mode == resumeMode {
			return m, m.updateResume(key)
		}
		if m.settings.mode == deleteMode {
			return m, m.updateDelete(key)
		}
		if m.settings.mode == relatedMode {
			return m, m.updateRelated(msg)
		}
		if m.settings.mode == episodeMode {
			return m, m.updateEpisodeSearch(msg)
		}
		if m.settings.mode == quotaMode {
			switch key {
			case "esc":
				if !m.settings.table.QuotaWidget {
					m.stopQuota()
				}
				m.closeInput()
				return m, m.loadPreview()
			case "r":
				return m, m.loadQuota()
			case "up", "k":
				m.scrollQuota(-1)
			case "down", "j":
				m.scrollQuota(1)
			case "pgup":
				m.scrollQuota(-m.quotaBodyHeight())
			case "pgdown":
				m.scrollQuota(m.quotaBodyHeight())
			}
			return m, nil
		}
		if m.settings.mode == previewLinksMode {
			return m, m.updatePreviewLinks(key)
		}
		if m.settings.mode != browseMode {
			return m, m.updateInput(msg)
		}
		switch key {
		case "esc":
			m.preview.ClearSelection()
		case "y":
			if m.previewFocused {
				if text := m.preview.SelectedText(); text != "" {
					return m, tea.SetClipboard(text)
				}
			}
		case "enter":
			if m.previewFocused {
				m.showPreviewLinks()
			} else {
				m.openResume()
			}
			return m, nil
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
		case "gg", "G":
			end := key == "G"
			if m.previewFocused {
				m.preview.ScrollToEdge(end)
			} else {
				m.selected, m.listTop = 0, 0
				if end {
					m.selected = max(0, len(m.rows)-1)
				}
			}
		case "up", "k", "down", "j":
			delta := 1
			if key == "up" || key == "k" {
				delta = -1
			}
			if m.previewFocused {
				m.preview.ScrollLines(delta)
			} else {
				start := m.listStart()
				if m.selected < start || m.selected >= start+m.listHeight() {
					m.selected = start
				} else {
					m.selected = max(0, min(len(m.rows)-1, m.selected+delta))
				}
				m.listTop = 0
			}
		case "left", "h", "right", "l":
			m.previewFocused = m.preview.Visible() && (key == "right" || key == "l")
			m.updateStatus()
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
		if m.settings.mode == statsMode {
			return m, m.updateStats(msg)
		}
		if m.settings.mode == relatedMode {
			return m, m.updateRelated(msg)
		}
		if m.settings.mode == episodeMode {
			return m, m.updateEpisodeSearch(msg)
		}
		if m.settings.mode != browseMode && m.settings.mode != resumeMode && m.settings.mode != deleteMode {
			return m, m.updateInput(msg)
		}
	}
	return m, nil
}

func (m *model) quit() tea.Cmd {
	m.providers.stopRead()
	m.stats.stopLoad()
	m.stopQuota()
	m.stopPreview()
	m.links.stop()
	m.related.stop()
	m.episode.stop()
	if cleanup := m.quota.icons.Delete(); cleanup != nil {
		return tea.Sequence(cleanup, tea.Quit)
	}
	return tea.Quit
}

func (m *model) applyCatalog(msg sessionsLoaded) tea.Cmd {
	m.listErr = msg.err
	// An indexed empty slice is a successful snapshot even with provider warnings.
	if msg.err != nil && len(msg.sessions) == 0 && (!msg.indexed || msg.sessions == nil) {
		if m.search.waiting {
			m.search.err = msg.err
		}
		m.updateStatus()
		return nil
	}
	return m.replaceSessions(msg.sessions)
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
	m.agentWidth = len("AGENT")
	for _, source := range m.sessionSources {
		m.agentWidth = max(m.agentWidth, ansi.StringWidth(m.agentName(source)))
	}
	refresh := false
	for i, session := range sessions {
		name := m.agentName(session.Ref.Source)
		m.agentWidth = max(m.agentWidth, ansi.StringWidth(name))
		row := sessionRow(session, name)
		old, found := previous[row.ref]
		unchanged := found && old.size == row.size && old.modifiedAt.Equal(row.modifiedAt)
		if unchanged || (found && row.ref == selectedRef && m.previewReady) {
			row.fields[columnMessages] = old.fields[columnMessages]
			row.inspectedActivity = old.inspectedActivity
		}
		if row.ref == selectedRef {
			refresh = !unchanged || m.previewErr != nil
		}
		m.items[i] = row
	}
	if m.rebuildRows(selectedRef) {
		if m.settings.mode == resumeMode {
			old, current := previous[selectedRef], m.selectedItem()
			if old.cwd != current.cwd || old.isSubagent != current.isSubagent {
				m.closeInput()
			}
		}
		m.updateStatus()
		if refresh && m.index == nil {
			return m.loadPreview()
		}
		return nil
	}
	m.listTop = 0
	return m.selectTranscript()
}

func (m *model) previewCell(mouse tea.Mouse) (x, y int) {
	_, right := m.split.Widths(m.width)
	return mouse.X - (m.width - right), mouse.Y - 1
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
	top := m.selected - m.listHeight()/2
	if m.listTop > 0 {
		top = m.listTop - 1
	}
	return max(0, min(top, len(m.rows)-m.listHeight()))
}

func (m *model) listHeight() int { return max(1, m.height-2) }

func (m *model) scrollSessionList(delta int) {
	start := m.listStart()
	if top := max(0, min(start+delta, len(m.rows)-m.listHeight())); top != start {
		m.listTop = top + 1
	}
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

func (m *model) previewOnScreen() bool {
	if m.width < 24 || m.height < 3 || !m.preview.Visible() || m.deletion.running {
		return false
	}
	switch m.settings.mode {
	case settingsMode, quotaMode, statsMode:
		return false
	}
	return true
}

func (m *model) nextPreviewPoll() tea.Cmd {
	if len(m.rows) == 0 || !m.previewOnScreen() {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelPreviewPoll = cancel
	return pollAfter(ctx, previewPollInterval, previewPoll{id: m.inspectionID})
}

func (m *model) selectTranscript() tea.Cmd {
	if m.settings.mode == previewLinksMode {
		m.closePreviewLinks()
	} else if m.settings.mode == resumeMode {
		m.closeInput()
	}
	m.stopPreview()
	m.previewReady = false
	m.previewRevision = ""
	m.previewErr = nil
	m.preview.SetBlocks(nil)
	m.updateStatus()
	return m.loadPreview()
}

func (m *model) loadPreview() tea.Cmd { return m.inspectPreview(false) }

func (m *model) inspectPreview(live bool) tea.Cmd {
	if len(m.rows) == 0 || !m.previewOnScreen() || m.cancelPreview != nil {
		return nil
	}
	m.stopPreviewPoll()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelPreview = cancel
	m.inspectionID++
	id, ref, inspector := m.inspectionID, m.selectedItem().ref, m.inspector
	ready, revision, index := m.previewReady, m.previewRevision, m.index
	return func() tea.Msg {
		result := sessionLoaded{id: id}
		if result.err = ctx.Err(); result.err != nil {
			return result
		}
		var session *entity.SessionInspection
		switch {
		case ready:
			session, result.err = inspector.Refresh(ctx, ref, revision)
		case index != nil && !live:
			initial, err := index.Inspect(ctx, ref)
			session, result.err = &initial, err
		default:
			initial, err := inspector.Execute(ctx, ref)
			session, result.err = &initial, err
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

func (m *model) agentName(source entity.SessionSource) string {
	if name := m.brands[source].Name; name != "" {
		return name
	}
	return string(source)
}

func sessionRow(metadata entity.SessionMetadata, agent string) item {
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
	return item{ref: metadata.Ref, parentRef: metadata.ParentRef, isSubagent: metadata.IsSubagent, title: metadata.Title, cwd: metadata.CWD, modifiedAt: sessionActivity(metadata), size: metadata.SizeBytes,
		fields: [columnCount]string{
			columnAgent: agent, columnSession: title, columnProject: project,
			columnMessages: "—", columnSize: formatSize(metadata.SizeBytes),
		}}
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
	blocks, count, _ := transcriptBlocksAt(entries, nil)
	return blocks, count
}

func transcriptBlocksAt(entries []entity.SessionEntry, span *entity.EpisodeSpan) ([]widgets.Block, int, int) {
	blocks := make([]widgets.Block, 0, len(entries))
	names := make(map[string]string)
	count := 0
	focus := -1
	for ordinal, entry := range entries {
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
		if span != nil && span.Entry == ordinal {
			if part, ok := transcripttext.EpisodeSpanText(entry, *span); ok {
				if block.Kind == widgets.BlockTool {
					if emptyToolPayload(block.Body) {
						block.Body = cmp.Or(part, "No tool output")
					}
					focus = len(blocks)
					block.Label = strings.TrimSpace("Match · " + block.Label)
					blocks = append(blocks, block)
				} else {
					if before := block.Body[:span.Start]; strings.TrimSpace(before) != "" {
						prefix := block
						prefix.Body = before
						blocks = append(blocks, prefix)
					}
					focus = len(blocks)
					match := block
					match.Label, match.Body, match.Plain = "Match", part, true
					blocks = append(blocks, match)
					if after := block.Body[span.End:]; strings.TrimSpace(after) != "" {
						block.Body = after
						blocks = append(blocks, block)
					}
				}
				continue
			}
		}
		if block.Kind == widgets.BlockTool && emptyToolPayload(block.Body) {
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks, count, focus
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
	if m.settings.mode == previewLinksMode {
		focus = "links"
		if m.links.path != "" {
			focus = "file"
		}
	}
	if m.listErr != nil && len(m.items) != 0 {
		state += " · refresh failed"
	}
	segments := []widgets.Cell{
		{Text: fmt.Sprintf("%d/%d", min(m.selected+1, len(m.rows)), len(m.rows)), Foreground: lipgloss.Color("255"), Background: lipgloss.Color("25")},
		{Text: state + " · focus: " + focus, Foreground: lipgloss.Color("255"), Background: lipgloss.Color("238")},
	}
	if m.links.notice != "" {
		segments = append(segments, widgets.Cell{Text: m.links.notice})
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
	} else if m.settings.nativeWidgetErr != nil {
		segments = append(segments, widgets.Cell{Text: "macOS widget unavailable"})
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
	switch m.settings.mode {
	case settingsMode:
		view.SetContent(m.settingsView())
		return view
	case episodeMode:
		view.MouseMode = tea.MouseModeCellMotion
		if m.episode.detail != nil {
			view.SetContent(m.episodeDetailView())
		} else {
			view.SetContent(m.episodeWorkspace())
		}
		return view
	}
	if m.settings.mode != quotaMode && m.settings.mode != statsMode && m.settings.mode != resumeMode &&
		m.settings.mode != deleteMode && m.settings.mode != relatedMode {
		view.MouseMode = tea.MouseModeCellMotion
	}

	rows := m.height - 1
	leftWidth, rightWidth := m.width, 0
	if m.preview.Visible() {
		leftWidth, rightWidth = m.split.Widths(m.width)
	}
	var left []string
	if m.settings.mode == previewLinksMode {
		left = m.previewLinksView(leftWidth, rows)
	} else {
		left = m.sessionListView(leftWidth, rows)
	}
	body := strings.Join(left, "\n")
	if m.preview.Visible() {
		header, content := "PREVIEW", m.preview.View()
		if m.previewReady && m.previewErr != nil {
			header = "PREVIEW · Live read failed"
		}
		if !m.previewReady {
			if m.cancelPreview != nil {
				content = "Loading transcript…"
			} else if m.previewErr != nil {
				content = widgets.RenderRow([]widgets.Cell{{Text: "Could not read transcript: " + m.previewErr.Error()}}, rightWidth)
			}
		}
		body = m.split.Render(left, header+"\n"+content, m.width, rows)
	}
	footer := m.status.ViewWithRight(m.width, m.quotaWidgetCells())
	if m.settings.mode == commandMode || m.settings.mode == searchMode {
		footer = m.settings.input.View()
	}
	content := body + "\n" + footer
	if m.settings.mode == quotaMode {
		content = m.quotaPopup(content)
	} else if m.settings.mode == statsMode {
		content = m.statsPopup(content)
	} else if m.settings.mode == resumeMode {
		content = m.resumePopup(content)
	} else if m.settings.mode == deleteMode {
		content = m.deletePopup(content)
	} else if m.settings.mode == relatedMode {
		content = m.relatedPopup(content)
	} else if m.settings.mode == helpMode {
		content = m.helpPopup(content)
	}
	view.SetContent(content)
	return view
}

func (m *model) sessionListView(leftWidth, rows int) []string {
	left := make([]string, rows)
	columns := m.settings.table.Columns
	if leftWidth < 48 && len(columns) > 2 {
		columns = columns[:2]
	}
	start := m.listStart()
	end := min(len(m.rows), start+rows-1)
	dates, dateWidth := m.activityCells(columns, start, end)
	reserved := 1 + len(columns) // Selection marker and column gaps.
	if slices.Contains(columns, "session") {
		reserved++
	}
	agentWidth := min(max(len("AGENT"), m.agentWidth), max(1, leftWidth-reserved))
	left[0] = listRow([columnCount]string{
		columnAgent: "AGENT", columnSession: "SESSION", columnDate: "DATE",
		columnProject: "PROJECT", columnMessages: "MSGS", columnSize: "SIZE",
	}, columns, leftWidth, agentWidth, dateWidth, false, "", "39")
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
			fields[columnDate] = dates[i-start]
		}
		title, marker := row.decorateTitle(fields[columnSession], leftWidth)
		fields[columnSession] = title
		left[i-start+1] = listRow(fields, columns, leftWidth, agentWidth, dateWidth, i == m.selected, marker, m.brands[item.ref.Source].Color)
	}
	return left
}

var columnIndexes = map[string]int{
	"agent": columnAgent, "session": columnSession, "date": columnDate,
	"project": columnProject, "msgs": columnMessages, "size": columnSize,
}

func listRow(fields [columnCount]string, columns []string, width, agentWidth, dateWidth int, selected bool, marker, agentColor string) string {
	available := [columnCount]widgets.Cell{
		columnAgent:    {Text: fields[columnAgent], Width: agentWidth, Foreground: lipgloss.Color(agentColor)},
		columnSession:  {Text: fields[columnSession]},
		columnDate:     {Text: fields[columnDate], Width: dateWidth},
		columnProject:  {Text: fields[columnProject], Width: 9, Foreground: lipgloss.Color("150")},
		columnMessages: {Text: fields[columnMessages], Width: 4},
		columnSize:     {Text: fields[columnSize], Width: 6},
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
			if session == 0 && columns[0] == "agent" && agentColor != "" {
				highlight.Background = lipgloss.Color("236")
			} else {
				highlight.Foreground = lipgloss.Color("255")
				highlight.Background = lipgloss.Color("25")
			}
		}
	}
	return widgets.RenderRow(cells, width)
}
