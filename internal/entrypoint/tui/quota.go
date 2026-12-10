package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/entrypoint/quotaview"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const quotaPollInterval = time.Minute

type quotaReading struct {
	snapshot entity.QuotaSnapshot
	err      error
	active   bool
}

type quotaState struct {
	providers       []ports.QuotaProvider
	readings        map[entity.SessionSource]quotaReading
	fundsReader     ports.OpenRouterFundsRepository
	fundsGeneration uint64
	active          func(context.Context, entity.SessionSource) bool
	icons           widgets.KittyIcons
	ctx             context.Context
	cancel          context.CancelFunc
	cancelPoll      context.CancelFunc
	id              uint64
	loading         bool
	funds           quotaview.OpenRouterReading
	scroll          int
}

type quotaTick struct{ id uint64 }
type quotaLoaded struct {
	id              uint64
	full            bool
	readings        []quotaReading
	funds           quotaview.OpenRouterReading
	fundsGeneration uint64
}

func (m *model) replaceOpenRouterFunds(reader ports.OpenRouterFundsRepository) {
	m.quota.fundsReader = reader
	m.quota.funds = quotaview.OpenRouterReading{}
	m.quota.fundsGeneration++
}

func (m *model) openQuota() tea.Cmd {
	m.stopPreview()
	m.settings.mode = quotaMode
	m.quota.scroll = 0
	return m.startQuota()
}

func (m *model) syncQuotaWidget() tea.Cmd {
	enabled := m.settings.table.QuotaWidget && m.quota.active != nil
	icons := m.quota.icons.SetEnabled(enabled)
	if enabled {
		return tea.Batch(m.startQuota(), icons)
	}
	m.stopQuota()
	return nil
}

func (m *model) startQuota() tea.Cmd {
	q := &m.quota
	if q.ctx == nil {
		q.ctx, q.cancel = context.WithCancel(m.ctx)
		q.readings = make(map[entity.SessionSource]quotaReading, len(q.providers))
		q.funds = quotaview.OpenRouterReading{}
	}
	return m.loadQuota()
}

func (m *model) stopQuota() {
	q := &m.quota
	if q.cancel != nil {
		q.cancel()
		q.ctx, q.cancel, q.loading = nil, nil, false
		q.cancelPoll = nil
	}
}

func (m *model) loadQuota() tea.Cmd {
	q := &m.quota
	if q.ctx == nil || q.loading {
		return nil
	}
	if q.cancelPoll != nil {
		q.cancelPoll()
		q.cancelPoll = nil
	}
	q.id++
	q.loading = true
	ctx, providers, id := q.ctx, q.providers, q.id
	funds, fundsReader := q.funds, q.fundsReader
	fundsGeneration := q.fundsGeneration
	full, activity := m.settings.mode == quotaMode, q.active
	widget := m.settings.table.QuotaWidget
	return func() tea.Msg {
		result := quotaLoaded{id: id, full: full, readings: make([]quotaReading, len(providers)), fundsGeneration: fundsGeneration}
		read := func(source entity.SessionSource, reader ports.QuotaRepository) quotaReading {
			active := widget && activity != nil && ctx.Err() == nil && activity(ctx, source)
			if !full && !active {
				return quotaReading{}
			}
			reading := readQuota(ctx, reader)
			reading.active = active
			return reading
		}
		var wg sync.WaitGroup
		if full && fundsReader != nil {
			wg.Go(func() { result.funds = funds.Refresh(ctx, fundsReader) })
		}
		for i, provider := range providers {
			wg.Go(func() { result.readings[i] = read(provider.Source, provider.Reader) })
		}
		wg.Wait()
		return result
	}
}

func readQuota(ctx context.Context, reader ports.QuotaRepository) quotaReading {
	if err := ctx.Err(); err != nil {
		return quotaReading{err: err}
	}
	if reader == nil {
		return quotaReading{err: errors.New("quota reader unavailable")}
	}
	snapshot, err := reader.Read(ctx)
	return quotaReading{snapshot: snapshot, err: err}
}

func (r *quotaReading) accept(next quotaReading) {
	r.err = next.err
	if next.snapshot.Available() && !next.snapshot.ObservedAt.Before(r.snapshot.ObservedAt) {
		r.snapshot = next.snapshot
	}
}

func (m *model) acceptQuota(msg quotaLoaded) tea.Cmd {
	q := &m.quota
	if q.ctx == nil || q.id != msg.id {
		return nil
	}
	q.loading = false
	for i, provider := range q.providers {
		next := msg.readings[i]
		reading := q.readings[provider.Source]
		reading.active = next.active
		if msg.full || next.active {
			reading.accept(next)
		}
		q.readings[provider.Source] = reading
	}
	fundsCurrent := msg.full && msg.fundsGeneration == q.fundsGeneration
	if fundsCurrent {
		q.funds = msg.funds
	}
	if m.settings.mode == quotaMode && !fundsCurrent {
		// The popup still needs a full read with the current OpenRouter credential.
		return m.loadQuota()
	}
	ctx, cancel := context.WithCancel(q.ctx)
	q.cancelPoll = cancel
	return pollAfter(ctx, quotaPollInterval, quotaTick{id: q.id})
}

func (m *model) quotaWidgetCells() []widgets.Cell {
	if !m.settings.table.QuotaWidget {
		return nil
	}
	q := &m.quota
	var cells []widgets.Cell
	for _, provider := range q.providers {
		r := q.readings[provider.Source]
		if !r.active {
			continue
		}
		window, label := r.snapshot.CompactWindow()
		if window == nil {
			continue
		}
		remaining := *window.RemainingPercent
		fg := "42"
		if remaining <= 10 {
			fg = "203"
		} else if remaining <= 30 {
			fg = "214"
		}
		brand := m.brands[provider.Source]
		mark := brand.Mark
		if mark == "" {
			mark = strings.ToUpper(string(provider.Source)[:1])
		}
		markColor := lipgloss.Color(brand.Color)
		if icon, rgb := q.icons.Placeholder(string(provider.Source)); icon != "" {
			mark, markColor = icon, rgb
		}
		text := fmt.Sprintf("%s %.0f%%", label, remaining)
		if r.err != nil || r.snapshot.Source == entity.QuotaSessionLog {
			text += "*"
		}
		cells = append(cells, widgets.Cell{Text: text, Foreground: lipgloss.Color(fg), Prefix: mark, PrefixForeground: markColor})
	}
	return cells
}

var quotaFaint = lipgloss.NewStyle().Foreground(lipgloss.Color("249"))

func (m *model) quotaWidth() int      { return max(1, min(70, m.width-8)) }
func (m *model) quotaBodyHeight() int { return max(0, m.height-6) }

func (m *model) scrollQuota(delta int) {
	body := m.quotaBody(time.Now(), m.quotaWidth())
	last := max(0, len(body)-m.quotaBodyHeight())
	m.quota.scroll = max(0, min(last, min(m.quota.scroll, last)+delta))
}

func (m *model) quotaPopup(background string) string {
	width, rows := m.quotaWidth(), m.quotaBodyHeight()
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")).Render("Plan usage")
	lines := []string{title, ""}
	body := m.quotaBody(time.Now(), width)
	start := min(m.quota.scroll, max(0, len(body)-rows))
	lines = append(lines, body[start:min(len(body), start+rows)]...)
	footer := "r refresh · Esc"
	if len(body) > rows {
		footer += " · ↑↓ scroll"
	}
	lines = append(lines, quotaNote(footer, width))
	content := lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n"))
	return widgets.RenderPopup(background, content, m.width, m.height)
}

func (m *model) quotaBody(now time.Time, width int) []string {
	q := &m.quota
	var lines []string
	if line := q.funds.Line(); line != "" {
		lines = append(lines, quotaNote(line, width), "")
	}
	for i, provider := range q.providers {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, quotaLines(m.agentName(provider.Source), q.readings[provider.Source], q.loading, now, width)...)
	}
	return lines
}

func quotaLines(name string, r quotaReading, loading bool, now time.Time, width int) []string {
	title := name + " quota"
	bold := lipgloss.NewStyle().Bold(true)
	heading := bold.Render(title)
	if !loading && r.err != nil {
		const status = "inactive"
		if left := width - len(status) - 1; left > 0 {
			heading = bold.Render(widgets.RenderRow([]widgets.Cell{{Text: title, Width: left}}, left)) +
				" " + quotaFaint.Render(status)
		} else {
			heading = quotaNote(status, width)
		}
	}
	lines := []string{heading}
	for _, row := range quotaview.AccountRows(r.snapshot, r.err != nil, now) {
		if row.Window != nil {
			lines = append(lines, quotaWindowLines(row.Text, row.Window, now, width)...)
		} else {
			lines = append(lines, quotaNote(row.Text, width))
		}
	}
	if loading {
		lines = append(lines, quotaNote("Checking "+name+" account…", width))
	}
	return lines
}

func quotaNote(text string, width int) string {
	return quotaFaint.Render(widgets.RenderRow([]widgets.Cell{{Text: text}}, width))
}

func quotaWindowLines(label string, window *entity.QuotaWindow, now time.Time, width int) []string {
	labelWidth := min(10, width/4)
	inline := width >= 55
	barWidth := width - labelWidth - 11
	if inline {
		barWidth -= 24
	}
	barWidth = max(1, min(24, barWidth))
	text := quotaview.FormatWindow(label, window, now)
	if label == "mo" && labelWidth < len(text.Label) {
		text.Label = label
	}
	bar := quotaFaint.Render(strings.Repeat("─", barWidth))
	if window.RemainingPercent != nil {
		fill, track := quotaview.ProgressColors(text.Used)
		bar = widgets.ProgressBar(barWidth, text.Used/100, fill, track)
	}
	label = widgets.RenderRow([]widgets.Cell{{Text: text.Label, Width: labelWidth}}, labelWidth)
	line := fmt.Sprintf("%s %s %9s", label, bar, text.Usage)
	if inline {
		return []string{line + "  " + quotaNote(text.Reset, width-labelWidth-barWidth-13)}
	}
	return []string{line, quotaNote("  "+text.Reset, width)}
}
