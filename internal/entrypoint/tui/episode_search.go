package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type episodeSearcher interface {
	SearchEpisodes(context.Context, string, int) (entity.EpisodeSearchResult, error)
	OpenEpisode(context.Context, entity.EpisodeAnchor) (entity.SessionInspection, error)
}

type episodeFocus uint8

const (
	episodeQueryFocus episodeFocus = iota
	episodeResultsFocus
	episodePreviewFocus
)

type episodeSession struct {
	hits []entity.EpisodeHit
}

type episodeState struct {
	id            uint64
	cancel        context.CancelFunc
	input         textinput.Model
	focus         episodeFocus
	query         string
	searching     bool
	results       entity.EpisodeSearchResult
	sessions      []episodeSession
	selected      int
	preview       *widgets.Preview
	inspection    *entity.SessionInspection
	previewErr    error
	openWhenReady bool
	detail        *widgets.Preview
	detailFocus   int
	err           error
}

type episodeSearchLoaded struct {
	id      uint64
	results entity.EpisodeSearchResult
	err     error
}

type episodeOpened struct {
	id         uint64
	inspection entity.SessionInspection
	blocks     []widgets.Block
	err        error
}

func (s *episodeState) stop() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (m *model) openEpisodeSearch() tea.Cmd {
	m.finishDividerDrag()
	s := &m.episode
	s.stop()
	*s = episodeState{id: s.id + 1, input: textinput.New()}
	s.input.Prompt = "Query: "
	s.input.Placeholder = "Type a query, then press Enter"
	s.input.CharLimit = 4096
	m.settings.mode = episodeMode
	if !m.activityTickPending {
		m.activityNow = time.Now()
	}
	m.resizeEpisodeSearch()
	return tea.Batch(s.input.Focus(), m.nextActivityTick())
}

func (m *model) submitEpisodeSearch() tea.Cmd {
	s := &m.episode
	query := strings.TrimSpace(s.input.Value())
	if query == "" {
		return nil
	}
	index, ok := m.index.(episodeSearcher)
	if !ok {
		s.err = errors.New("Local episode index is unavailable")
		return nil
	}
	s.stop()
	s.id++
	s.query, s.searching, s.err = query, true, nil
	s.sessions, s.results, s.selected = nil, entity.EpisodeSearchResult{}, 0
	s.preview, s.inspection, s.previewErr, s.openWhenReady = nil, nil, nil, false
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	s.cancel = cancel
	id := s.id
	return func() tea.Msg {
		results, err := index.SearchEpisodes(ctx, query, 32)
		return episodeSearchLoaded{id: id, results: results, err: err}
	}
}

func (m *model) acceptEpisodeSearch(msg episodeSearchLoaded) tea.Cmd {
	s := &m.episode
	if m.settings.mode != episodeMode || s.cancel == nil || s.id != msg.id {
		return nil
	}
	s.stop()
	s.searching, s.results, s.err = false, msg.results, msg.err
	type sessionKey struct {
		scope entity.SessionIndexScope
		id    string
	}
	positions := make(map[sessionKey]int)
	for _, hit := range msg.results.Hits {
		a := hit.Anchor
		key := sessionKey{a.Scope, a.SessionID}
		position, found := positions[key]
		if !found {
			position = len(s.sessions)
			positions[key] = position
			s.sessions = append(s.sessions, episodeSession{})
		} else if s.sessions[position].hits[0].Anchor.Revision != a.Revision {
			// Snapshot ranges from different revisions cannot share a preview.
			continue
		}
		s.sessions[position].hits = append(s.sessions[position].hits, hit)
	}
	if len(s.sessions) == 0 {
		return nil
	}
	return m.loadEpisodePreview()
}

func (m *model) loadEpisodePreview() tea.Cmd {
	s := &m.episode
	index, ok := m.index.(episodeSearcher)
	if !ok || len(s.sessions) == 0 {
		return nil
	}
	s.stop()
	s.id++
	s.preview, s.inspection, s.previewErr, s.openWhenReady = nil, nil, nil, false
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	s.cancel = cancel
	id, hits := s.id, s.sessions[s.selected].hits
	return func() tea.Msg {
		inspection, err := index.OpenEpisode(ctx, hits[0].Anchor)
		if err != nil {
			return episodeOpened{id: id, err: err}
		}
		return episodeOpened{id: id, inspection: inspection, blocks: matchingEpisodeBlocks(inspection.Entries, hits)}
	}
}

func matchingEpisodeBlocks(entries []entity.SessionEntry, hits []entity.EpisodeHit) []widgets.Block {
	ordered := slices.Clone(hits)
	slices.SortStableFunc(ordered, func(a, b entity.EpisodeHit) int {
		return cmp.Compare(a.FirstEntry, b.FirstEntry)
	})
	var blocks []widgets.Block
	for _, hit := range ordered {
		start := hit.FirstEntry
		end := hit.LastEntry
		if start < 0 || end < start || end >= len(entries) || hit.Anchor.Span.Entry < start || hit.Anchor.Span.Entry > end {
			continue
		}
		span := hit.Anchor.Span
		span.Entry -= start
		part, _, _ := transcriptBlocksAt(entries[start:end+1], &span)
		if len(part) == 0 {
			continue
		}
		part[0].Label = fmt.Sprintf("Episode %d · %s", hit.Anchor.Episode+1, cmp.Or(hit.Intent, part[0].Label, "Matched"))
		blocks = append(blocks, part...)
	}
	return blocks
}

func (m *model) acceptEpisodeOpen(msg episodeOpened) {
	s := &m.episode
	if m.settings.mode != episodeMode || s.cancel == nil || s.id != msg.id {
		return
	}
	s.stop()
	s.previewErr = msg.err
	if msg.err != nil {
		s.openWhenReady = false
		return
	}
	preview := widgets.NewPreview()
	preview.SetBlocks(msg.blocks)
	for _, hit := range s.sessions[s.selected].hits {
		if hit.Anchor.Span.Kind == entity.EpisodeToolCall || hit.Anchor.Span.Kind == entity.EpisodeToolResult {
			preview.ToggleTools()
			break
		}
	}
	s.preview, s.inspection = &preview, &msg.inspection
	m.resizeEpisodeSearch()
	if s.openWhenReady {
		m.showEpisodeSession()
	}
}

func (m *model) showEpisodeSession() {
	s := &m.episode
	if len(s.sessions) == 0 || s.previewErr != nil || m.height < 8 {
		return
	}
	if s.inspection == nil {
		s.openWhenReady = s.cancel != nil
		return
	}
	s.openWhenReady = false
	anchor := s.sessions[s.selected].hits[0].Anchor
	blocks, _, focus := transcriptBlocksAt(s.inspection.Entries, &anchor.Span)
	if focus < 0 {
		s.previewErr = ports.ErrEpisodeEvidenceStale
		return
	}
	preview := widgets.NewPreview()
	preview.SetBlocks(blocks)
	s.detail, s.detailFocus = &preview, focus
	m.resizeEpisodeSearch()
}

func (m *model) setEpisodeFocus(focus episodeFocus) tea.Cmd {
	s := &m.episode
	if s.focus == focus {
		return nil
	}
	s.focus = focus
	if focus == episodeQueryFocus {
		return s.input.Focus()
	}
	s.input.Blur()
	return nil
}

func (m *model) selectEpisodeSession(index int) tea.Cmd {
	s := &m.episode
	index = max(0, min(index, len(s.sessions)-1))
	if len(s.sessions) == 0 || index == s.selected {
		return nil
	}
	s.selected = index
	return m.loadEpisodePreview()
}

func (m *model) updateEpisodeSearch(msg tea.Msg) tea.Cmd {
	s := &m.episode
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			if s.detail != nil {
				s.detail = nil
				return nil
			}
			s.stop()
			*s = episodeState{id: s.id}
			m.closeInput()
			return nil
		}
		if s.detail != nil {
			if scrollEpisodePreview(s.detail, key.String()) {
				s.detailFocus = -1
			}
			return nil
		}
		switch key.String() {
		case "tab":
			return m.setEpisodeFocus((s.focus + 1) % 3)
		case "shift+tab":
			return m.setEpisodeFocus((s.focus + 2) % 3)
		case "ctrl+r":
			return m.submitEpisodeSearch()
		case "enter":
			if s.focus == episodeQueryFocus {
				return m.submitEpisodeSearch()
			}
			m.showEpisodeSession()
			return nil
		}
		switch s.focus {
		case episodeResultsFocus:
			switch key.String() {
			case "up", "k":
				return m.selectEpisodeSession(s.selected - 1)
			case "down", "j":
				return m.selectEpisodeSession(s.selected + 1)
			case "pgup":
				return m.selectEpisodeSession(s.selected - m.episodeResultRows())
			case "pgdown":
				return m.selectEpisodeSession(s.selected + m.episodeResultRows())
			}
		case episodePreviewFocus:
			scrollEpisodePreview(s.preview, key.String())
		}
	}
	if s.focus == episodeQueryFocus && s.detail == nil {
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return cmd
	}
	return nil
}

func scrollEpisodePreview(preview *widgets.Preview, key string) bool {
	if preview == nil {
		return false
	}
	switch key {
	case "up", "k":
		preview.ScrollLines(-1)
	case "down", "j":
		preview.ScrollLines(1)
	case "pgup":
		preview.ScrollPages(-1)
	case "pgdown":
		preview.ScrollPages(1)
	case "home":
		preview.ScrollToEdge(false)
	case "end", "G", "shift+g":
		preview.ScrollToEdge(true)
	default:
		return false
	}
	return true
}

func (m *model) episodeResultRows() int { return min(8, max(1, (m.height-5)/3)) }

func (m *model) episodeResultStart() int {
	rows := m.episodeResultRows()
	return max(0, min(m.episode.selected-rows/2, len(m.episode.sessions)-rows))
}

func (m *model) resizeEpisodeSearch() {
	s := &m.episode
	s.input.SetWidth(max(1, m.width-ansi.StringWidth(s.input.Prompt)-2))
	if s.preview != nil {
		s.preview.Resize(m.width, max(0, m.height-5-m.episodeResultRows()))
	}
	if s.detail != nil {
		s.detail.Resize(m.width, m.height-2)
		if s.detailFocus >= 0 {
			s.detail.FocusBlock(s.detailFocus)
		}
	}
}

func (m *model) clickEpisodeSearch(y int) tea.Cmd {
	if m.episode.detail != nil || m.height < 8 {
		return nil
	}
	switch {
	case y == 1:
		return m.setEpisodeFocus(episodeQueryFocus)
	case y >= 3 && y < 3+m.episodeResultRows():
		m.setEpisodeFocus(episodeResultsFocus)
		if i := m.episodeResultStart() + y - 3; i < len(m.episode.sessions) {
			return m.selectEpisodeSession(i)
		}
	case y >= 3+m.episodeResultRows() && y < m.height-1:
		return m.setEpisodeFocus(episodePreviewFocus)
	}
	return nil
}

func (m *model) scrollEpisodeSearch(y, delta int) tea.Cmd {
	if delta == 0 || m.height < 8 {
		return nil
	}
	s := &m.episode
	if s.detail != nil {
		s.detailFocus = -1
		s.detail.ScrollLines(delta)
	} else if y >= 3+m.episodeResultRows() && s.preview != nil {
		s.preview.ScrollLines(delta)
	} else if y >= 3 && y < 3+m.episodeResultRows() {
		return m.selectEpisodeSession(s.selected + delta)
	}
	return nil
}

func (m *model) episodeDetailView() string {
	s := &m.episode
	hit := s.sessions[s.selected].hits[0]
	title := cmp.Or(s.inspection.Metadata.Title, hit.SessionTitle, hit.Intent, hit.Anchor.SessionID)
	header := widgets.RenderRow([]widgets.Cell{{Text: "SESSION · " + title}}, m.width)
	footer := widgets.RenderRow([]widgets.Cell{{Text: "Esc search results"}}, m.width)
	return header + "\n" + s.detail.View() + "\n" + footer
}

func (m *model) episodeWorkspace() string {
	s := &m.episode
	line := func(text string) string { return widgets.RenderRow([]widgets.Cell{{Text: text}}, m.width) }
	focus := func(target episodeFocus, title string) string {
		if s.focus == target {
			return "› " + title
		}
		return "  " + title
	}
	lines := []string{line(focus(episodeQueryFocus, "Episode search · indexed history")), s.input.View()}
	if m.height < 8 {
		return strings.Join(append(lines, line("Resize terminal · Esc")), "\n")
	}
	lines = append(lines, line(focus(episodeResultsFocus, fmt.Sprintf("Sessions · %d", len(s.sessions)))))
	rows := m.episodeResultRows()
	start := m.episodeResultStart()
	end := min(start+rows, len(s.sessions))
	dates := make([]string, end-start)
	agentWidth, dateWidth := len("AGENT"), len("DATE")
	for i := start; i < end; i++ {
		hit := s.sessions[i].hits[0]
		agentWidth = max(agentWidth, ansi.StringWidth(m.agentName(hit.Anchor.Scope.Source)))
		dates[i-start] = formatActivityTime(hit.Activity, m.activityNow, m.settings.table)
		dateWidth = max(dateWidth, ansi.StringWidth(dates[i-start]))
	}
	for i := start; i < end; i++ {
		hits := s.sessions[i].hits
		hit := hits[0]
		fields := [columnCount]string{
			columnAgent:   m.agentName(hit.Anchor.Scope.Source),
			columnSession: fmt.Sprintf("%s · %d ep.", cmp.Or(hit.SessionTitle, hit.Intent, hit.Anchor.SessionID), len(hits)),
			columnDate:    dates[i-start],
		}
		lines = append(lines, listRow(fields, []string{"agent", "session", "date"}, m.width,
			min(agentWidth, m.width/3), dateWidth, i == s.selected, "", m.brands[hit.Anchor.Scope.Source].Color))
	}
	if len(s.sessions) == 0 {
		switch {
		case s.searching:
			lines = append(lines, line("Searching indexed history…"))
		case s.query != "" && s.err == nil:
			lines = append(lines, line("No indexed sessions match"))
		default:
			lines = append(lines, line("Press Enter to search"))
		}
	}
	for len(lines) < 3+rows {
		lines = append(lines, "")
	}
	lines = append(lines, line(focus(episodePreviewFocus, "Preview · matching episodes")))
	switch {
	case s.preview != nil:
		lines = append(lines, strings.Split(s.preview.View(), "\n")...)
	case s.previewErr != nil:
		lines = append(lines, line(s.previewErr.Error()))
	case s.cancel != nil && !s.searching:
		lines = append(lines, line("Loading matching episodes…"))
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	status := "Tab focus · Enter search/open · Esc"
	if s.results.Pending {
		status += " · Indexing cached transcripts"
	} else if s.results.ProvidersSyncing {
		status += " · Provider history incomplete"
	}
	if s.err != nil {
		status = s.err.Error()
	}
	return strings.Join(append(lines[:m.height-1], line(status)), "\n")
}
