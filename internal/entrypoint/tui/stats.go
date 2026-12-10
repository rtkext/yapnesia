package tui

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	widgets "yapnesia/pkg/tui"

	tea "charm.land/bubbletea/v2"
)

const (
	statsPeriod = iota
	statsModel
	statsAgent
	statsProject
)

var statsFields = [...]string{"Period", "Model", "Agent", "Project"}
var statsPeriods = [...]struct {
	label string
	days  int
}{{"7 days", 7}, {"30 days", 30}, {"90 days", 90}, {"All time", 0}}

type statsState struct {
	reader     usecases.TokenUsageUseCase
	until      time.Time
	cancel     context.CancelFunc
	id         uint64
	rows       entity.TokenUsageTotals
	err        error
	summary    usecases.TokenUsageSummary
	field      int
	period     int
	filters    [len(statsFields)]*string
	picker     *widgets.Picker
	choices    []*string
	scroll     int
	details    bool
	refreshing bool
}

type statsLoaded struct {
	id   uint64
	rows entity.TokenUsageTotals
	err  error
}

func (m *model) openStats() tea.Cmd {
	m.stopPreview()
	m.settings.mode = statsMode
	m.stats = statsState{reader: m.stats.reader, id: m.stats.id, period: 1, until: time.Now()}
	return m.loadStats()
}

func (s *statsState) stopLoad() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func (m *model) loadStats() tea.Cmd { return m.readStats(false) }

func (m *model) readStats(refresh bool) tea.Cmd {
	s := &m.stats
	s.stopLoad()
	s.id++
	m.indexState.statsDirty = false
	s.refreshing = refresh
	if refresh {
		s.until = time.Now()
	} else {
		s.rows, s.err, s.scroll = nil, nil, 0
		s.summary = usecases.TokenUsageSummary{}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	s.cancel = cancel
	id, reader, until, index := s.id, s.reader, s.until, m.index
	var since time.Time
	if days := statsPeriods[s.period].days; days != 0 {
		since = until.AddDate(0, 0, -days)
	}
	return func() tea.Msg {
		if index != nil {
			rows, err := index.Stats(ctx, since, until)
			return statsLoaded{id, rows, err}
		}
		rows, err := reader.Load(ctx, since, until)
		return statsLoaded{id, rows, err}
	}
}

func (m *model) acceptStats(msg statsLoaded) {
	s := &m.stats
	if m.settings.mode != statsMode || s.cancel == nil || msg.id != s.id {
		return
	}
	s.stopLoad()
	s.rows, s.err, s.refreshing = msg.rows, msg.err, false
	if s.details && s.err == nil {
		s.details, s.scroll = false, 0
	}
	s.summarize()
}

func (s *statsState) summarize() {
	filter := usecases.TokenUsageFilter{Model: s.filters[statsModel], Project: s.filters[statsProject]}
	if agent := s.filters[statsAgent]; agent != nil {
		filter.Agent = entity.SessionSource(*agent)
	}
	s.summary = usecases.SummarizeTokenUsage(s.rows, filter)
}

func (m *model) statsValueLabel(field int, value *string) string {
	switch {
	case value == nil:
		return "All"
	case *value == "":
		return "Unknown"
	case field == statsAgent:
		return m.agentName(entity.SessionSource(*value))
	default:
		return *value
	}
}

func (m *model) openStatsPicker() tea.Cmd {
	s := &m.stats
	var options []widgets.PickerOption
	selected := s.period
	if s.field == statsPeriod {
		for _, period := range statsPeriods {
			options = append(options, widgets.PickerOption{Label: period.label})
		}
	} else {
		if s.cancel != nil && !s.refreshing {
			return nil
		}
		keys := make(map[string]struct{})
		for key := range s.rows {
			var value string
			switch s.field {
			case statsModel:
				value = key.Model
			case statsAgent:
				value = string(key.Agent)
			case statsProject:
				value = key.Project
			}
			keys[value] = struct{}{}
		}
		options, selected = []widgets.PickerOption{{Label: "All"}}, 0
		s.choices = []*string{nil}
		values := slices.Sorted(maps.Keys(keys))
		var projectLabels map[string]string
		if s.field == statsProject {
			projectLabels = statsProjectLabels(values)
		}
		for _, value := range values {
			s.choices = append(s.choices, &value)
			label := m.statsValueLabel(s.field, &value)
			if s.field == statsProject {
				label = projectLabels[value]
			}
			options = append(options, widgets.PickerOption{Label: label, Search: value})
			if current := s.filters[s.field]; current != nil && *current == value {
				selected = len(options) - 1
			}
		}
	}
	picker, cmd := widgets.NewPicker(options, selected)
	picker.Resize(m.statsWidth())
	s.picker = &picker
	return cmd
}

func (m *model) updateStats(msg tea.Msg) tea.Cmd {
	s := &m.stats
	if k, ok := msg.(tea.KeyPressMsg); ok {
		if s.picker != nil {
			switch k.String() {
			case "esc":
				s.picker = nil
				return nil
			case "enter":
				selected, ok := s.picker.Selected()
				if !ok {
					return nil
				}
				s.picker = nil
				if s.field == statsPeriod {
					if s.period != selected {
						s.period = selected
						return m.loadStats()
					}
				} else {
					s.filters[s.field] = s.choices[selected]
					s.summarize()
					s.scroll = 0
				}
				return nil
			}
		} else {
			switch k.String() {
			case "esc":
				if s.details {
					s.details, s.scroll = false, 0
					return nil
				}
				s.stopLoad()
				*s = statsState{reader: s.reader, id: s.id}
				m.closeInput()
				return m.loadPreview()
			case "i":
				if s.err != nil {
					s.details, s.scroll = !s.details, 0
				}
			case "tab":
				if !s.details {
					s.field = (s.field + 1) % len(statsFields)
				}
			case "shift+tab":
				if !s.details {
					s.field = (s.field + len(statsFields) - 1) % len(statsFields)
				}
			case "enter":
				if !s.details {
					return m.openStatsPicker()
				}
			case "up", "k":
				m.scrollStats(-1)
			case "down", "j":
				m.scrollStats(1)
			case "pgup":
				m.scrollStats(-m.statsBodyHeight())
			case "pgdown":
				m.scrollStats(m.statsBodyHeight())
			}
			return nil
		}
	}
	if s.picker != nil {
		return s.picker.Update(msg)
	}
	return nil
}

func statsProjectLabels(paths []string) map[string]string {
	counts := make(map[string]int)
	suffixes := func(path string) []string {
		parts := strings.Split(filepath.ToSlash(path), "/")
		var labels []string
		for i := len(parts) - 1; i >= 0; i-- {
			labels = append(labels, strings.Join(parts[i:], "/"))
		}
		return labels
	}
	for _, path := range paths {
		for _, label := range suffixes(path) {
			counts[label]++
		}
	}
	names := make(map[string]string, len(paths))
	for _, path := range paths {
		names[path] = path
		for _, label := range suffixes(path) {
			if counts[label] == 1 {
				names[path] = label
				break
			}
		}
	}
	names[""] = "Unknown"
	return names
}

func compactTokens(n int64) string {
	value := float64(n)
	for _, suffix := range []string{"K", "M", "B", "T", "P", "E"} {
		if value < 1000 {
			break
		}
		value /= 1000
		if value < 1000 || suffix == "E" {
			return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(value, 'f', 2, 64), "0"), ".") + suffix
		}
	}
	return strconv.FormatInt(n, 10)
}
