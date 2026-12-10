package tui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// PickerOption may include searchable text beyond the displayed label.
type PickerOption struct {
	Label  string
	Search string
}

// Picker filters a list of labels and keeps the selected index in the original list.
type Picker struct {
	input   textinput.Model
	options []PickerOption
	matches []int
	cursor  int
}

func NewPicker(options []PickerOption, selected int) (Picker, tea.Cmd) {
	p := Picker{options: options, input: textinput.New()}
	p.input.Prompt = "Search: "
	p.filter()
	p.cursor = min(max(0, selected), max(0, len(p.matches)-1))
	return p, p.input.Focus()
}

func (p *Picker) filter() {
	query := strings.ToLower(strings.TrimSpace(p.input.Value()))
	p.matches = p.matches[:0]
	for i, option := range p.options {
		if strings.Contains(strings.ToLower(singleLine(option.Label)), query) ||
			strings.Contains(strings.ToLower(singleLine(option.Search)), query) {
			p.matches = append(p.matches, i)
		}
	}
	p.cursor = 0
}

func (p *Picker) Resize(width int) {
	p.input.SetWidth(max(1, width-ansi.StringWidth(p.input.Prompt)-1))
	p.input.SetCursor(p.input.Position())
}

func (p *Picker) Update(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "up":
			p.cursor = max(0, p.cursor-1)
			return nil
		case "down":
			p.cursor = min(p.cursor+1, max(0, len(p.matches)-1))
			return nil
		}
	}
	before := p.input.Value()
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	if p.input.Value() != before {
		p.filter()
	}
	return cmd
}

func (p Picker) Selected() (int, bool) {
	if len(p.matches) == 0 {
		return 0, false
	}
	return p.matches[p.cursor], true
}

func (p Picker) View(width, height int) []string {
	lines := []string{ansi.Truncate(p.input.View(), width, "")}
	if height <= 1 {
		return lines
	}
	if len(p.matches) == 0 {
		return append(lines, ansi.Truncate("No matching options", width, "…"))
	}
	rows := height - 1
	start := max(0, min(p.cursor-rows/2, len(p.matches)-rows))
	for i := start; i < min(len(p.matches), start+rows); i++ {
		prefix := "  "
		if i == p.cursor {
			prefix = "› "
		}
		lines = append(lines, RenderRow([]Cell{{Text: prefix + p.options[p.matches[i]].Label}}, width))
	}
	return lines
}
