package tui

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *model) statsWidth() int { return min(112, max(1, m.width-6)) }

func (m *model) statsLayout(width int) (header, footer []string, bodyHeight int) {
	s := &m.stats
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75"))
	muted := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	if s.details {
		header = []string{title.Render("Data coverage")}
		help := "↑↓ Scroll · Esc Back"
		if width < ansi.StringWidth(help) {
			help = "Esc Back"
		}
		footer = []string{muted.Render(help)}
	} else {
		heading := title.Render("SESSION STATISTICS")
		period := statsPeriods[s.period].label
		if statsPeriods[s.period].days > 0 {
			period = "Last " + period
		}
		if ansi.StringWidth(heading)+len(period)+2 <= width {
			heading = statsPair(heading, muted.Render(period), width)
		}
		header = append([]string{heading}, m.statsFilterChips(width)...)
		if m.height >= 20 {
			header = append(header, statsRule(width))
			footer = append(footer, statsRule(width))
		}
		help := "Tab Field · Enter Select · ↑↓ Scroll · Esc"
		if width < ansi.StringWidth(help) {
			help = "Tab · Enter · ↑↓ · Esc"
		}
		if width < ansi.StringWidth(help) {
			help = "Esc"
		}
		if s.err != nil {
			warning := lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render("Incomplete data")
			switch {
			case m.height <= 6 || width < 18:
				help = "i · Esc"
			case width < 26:
				footer = append(footer, ansi.Truncate(warning, width-4, "…")+" · i")
			default:
				footer = append(footer, statsPair(warning, muted.Render("i Details"), width))
			}
		}
		footer = append(footer, muted.Render(help))
	}
	return header, footer, max(1, min(38, m.height-4)-len(header)-len(footer))
}

func (m *model) statsFilterChips(width int) []string {
	s := &m.stats
	var lines []string
	var line string
	compact := m.height < 14 || width < 28
	for field, label := range statsFields {
		active := field == s.field
		if compact && !active {
			continue
		}
		value := "All " + strings.ToLower(label) + "s"
		if field == statsPeriod {
			value = statsPeriods[s.period].label
		} else if s.filters[field] != nil {
			value = m.statsValueLabel(field, s.filters[field])
		}
		cell := widgets.Cell{Text: " " + value + " ▾ ", Foreground: lipgloss.Color("252"), Background: lipgloss.Color("236")}
		if active {
			cell.Text = " › " + value + " ▾ "
			cell.Foreground, cell.Background = lipgloss.Color("16"), lipgloss.Color("75")
		}
		chip := widgets.RenderRow([]widgets.Cell{cell}, min(26, width))
		if line != "" && ansi.StringWidth(line)+2+ansi.StringWidth(chip) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += chip
	}
	return append(lines, line)
}

func (m *model) statsBodyHeight() int {
	_, _, height := m.statsLayout(m.statsWidth())
	return height
}

func (m *model) scrollStats(delta int) {
	end := max(0, len(m.statsLines(m.statsWidth()))-m.statsBodyHeight())
	m.stats.scroll = min(max(0, min(m.stats.scroll, end)+delta), end)
}

func (m *model) statsPopup(background string) string {
	s := &m.stats
	if m.height < 6 {
		return widgets.RenderPopup(background, "Stats · Esc", m.width, m.height)
	}
	width := m.statsWidth()
	var lines []string
	if s.picker != nil {
		title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75"))
		lines = []string{title.Render(statsFields[s.field])}
		lines = append(lines, s.picker.View(width, min(22, m.height-4))...)
		lines = append(lines, "↑↓ · Enter · Esc")
	} else {
		header, footer, height := m.statsLayout(width)
		body := m.statsLines(width)
		start := min(s.scroll, max(0, len(body)-height))
		lines = append(header, body[start:min(len(body), start+height)]...)
		lines = append(lines, footer...)
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "")
	}
	return widgets.RenderPopup(background, lipgloss.NewStyle().Width(width).Render(strings.Join(lines, "\n")), m.width, m.height)
}

func (m *model) statsLines(width int) []string {
	s := &m.stats
	if s.details {
		lines := strings.Split(ansi.Wrap(ansi.Strip(s.err.Error()), width, ""), "\n")
		for i, line := range lines {
			lines[i] = widgets.RenderRow([]widgets.Cell{{Text: line}}, width)
		}
		return lines
	}
	if s.cancel != nil && !s.refreshing {
		return []string{"Loading usage…"}
	}
	if len(s.summary.ByAgent) == 0 {
		if errors.Is(s.err, usecases.ErrSessionIndexIncomplete) && len(s.rows) == 0 {
			return []string{"Indexing usage…"}
		}
		if s.err != nil && len(s.rows) == 0 {
			return []string{"Usage unavailable"}
		}
		return []string{"No matching usage"}
	}
	heading := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("250"))
	lines := statsMetrics(s, width)
	if m.height >= 17 {
		lines = append(lines, statsRule(width))
	}
	lines = append(lines, heading.Render("USAGE BY AGENT"))
	segments := make([]widgets.ProgressSegment, 0, len(s.summary.ByAgent))
	for _, row := range s.summary.ByAgent {
		c := m.brands[entity.SessionSource(row.Key)].Color
		if c == "" {
			c = "75"
		}
		segments = append(segments, widgets.ProgressSegment{Weight: row.Tokens, Color: lipgloss.Color(c)})
	}
	if bar := widgets.StackedProgressBar(width, segments); bar != "" {
		lines = append(lines, bar)
	}
	total := s.summary.Tokens.Total
	for i, row := range s.summary.ByAgent {
		label := widgets.RenderRow([]widgets.Cell{{
			Text: "■ " + m.agentName(entity.SessionSource(row.Key)), Foreground: segments[i].Color,
		}}, width)
		lines = append(lines, statsPair(label, compactTokens(row.Tokens)+" · "+statsShare(row.Tokens, total), width))
	}
	if m.height >= 17 {
		lines = append(lines, statsRule(width))
	}
	lines = append(lines, heading.Render("USAGE BY PROJECT"))
	for _, row := range s.summary.ByProject {
		name := "Unknown"
		if row.Key != "" {
			name = filepath.Base(row.Key)
		}
		lines = append(lines, statsProjectRow(name, row.Tokens, total, width))
	}
	return lines
}

func statsMetrics(s *statsState, width int) []string {
	tokens := s.summary.Tokens
	rate, average := "—", "—"
	if tokens.CacheableInput > 0 {
		rate = statsShare(tokens.CachedInput, tokens.CacheableInput)
	}
	if days := statsPeriods[s.period].days; days != 0 {
		average = compactTokens(int64(math.Round(float64(tokens.Total) / float64(days))))
	}
	metrics := [...]struct{ label, value, color string }{
		{"Total tokens", compactTokens(tokens.Total), "75"},
		{"Cache hit rate", rate, "114"},
		{"Daily average", average, "189"},
	}
	if width >= 50 {
		var labels, values string
		for _, metric := range metrics {
			col := lipgloss.NewStyle().Width(width / len(metrics))
			labels += col.Foreground(lipgloss.Color("250")).Render(metric.label)
			values += col.Bold(true).Foreground(lipgloss.Color(metric.color)).Render(metric.value)
		}
		return []string{labels, values}
	}
	var lines []string
	for _, metric := range metrics {
		value := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(metric.color)).Render(metric.value)
		lines = append(lines, statsPair(metric.label, value, width))
	}
	return lines
}

func statsProjectRow(name string, tokens, total int64, width int) string {
	count, share := compactTokens(tokens), statsShare(tokens, total)
	if width < 48 {
		label := widgets.RenderRow([]widgets.Cell{{Text: name}}, width)
		return statsPair(label, count+" · "+share, width)
	}
	labelWidth := min(24, width/4)
	label := widgets.RenderRow([]widgets.Cell{{Text: name, Width: labelWidth}}, width)
	numbers := fmt.Sprintf("%7s  %7s", count, share)
	fraction := 0.0
	if total > 0 {
		fraction = float64(tokens) / float64(total)
	}
	bar := widgets.ProgressBar(width-labelWidth-ansi.StringWidth(numbers)-4, fraction, lipgloss.Color("75"), lipgloss.Color("236"))
	return label + "  " + bar + "  " + numbers
}

func statsShare(tokens, total int64) string {
	if total <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(tokens)/float64(total))
}

func statsRule(width int) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color("239")).Render(strings.Repeat("─", width))
}

func statsPair(left, right string, width int) string {
	space := width - ansi.StringWidth(right)
	if space < 2 {
		return ansi.Truncate(right, width, "…")
	}
	left = ansi.Truncate(left, space-1, "…")
	return left + strings.Repeat(" ", space-ansi.StringWidth(left)) + right
}
