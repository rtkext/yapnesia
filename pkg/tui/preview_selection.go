package tui

import (
	"image"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type previewSelection struct {
	anchor, end image.Point // Coordinates in the wrapped transcript, not the viewport.
	down, moved bool
}

// ClearSelection removes the highlight and cancels an active drag.
func (p *Preview) ClearSelection() { p.selection = previewSelection{} }

// BeginSelection records a press at zero-based viewport cell coordinates.
func (p *Preview) BeginSelection(x, y int) {
	p.ClearSelection()
	row := p.viewport.YOffset() + y
	if p.visible && x >= 0 && x < p.viewport.Width() && y >= 0 && y < p.viewport.Height() && row < p.viewport.TotalLineCount() {
		cell := image.Pt(x, row)
		p.selection = previewSelection{anchor: cell, end: cell, down: true}
	}
}

// ExtendSelection updates the highlight while the mouse is held down.
func (p *Preview) ExtendSelection(x, y int) {
	s := &p.selection
	if !s.down || p.viewport.Height() == 0 {
		return
	}
	offset := p.viewport.YOffset()
	s.moved = s.moved || image.Pt(x, offset+y) != s.anchor
	s.end = image.Pt(max(0, min(x, p.viewport.Width()-1)), offset+max(0, min(y, p.viewport.Height()-1, p.viewport.TotalLineCount()-offset-1)))
}

// EndSelection ends a press and reports whether it was a click, not a drag.
func (p *Preview) EndSelection(x, y int) bool {
	p.ExtendSelection(x, y)
	clicked := p.selection.down && !p.selection.moved
	p.selection.down = false
	return clicked
}

// SelectedText returns the highlighted visible text without terminal styling.
func (p Preview) SelectedText() string {
	if p.selection.anchor == p.selection.end {
		return ""
	}
	first, last := p.selection.bounds()
	lines := strings.Split(p.viewport.GetContent(), "\n")
	var text strings.Builder
	for y := first.Y; y <= last.Y; y++ {
		if y > first.Y {
			text.WriteByte('\n')
		}
		line := ansi.Cut(ansi.Strip(lines[y]), 0, p.viewport.Width())
		start, end := selectionColumns(line, y, first, last)
		text.WriteString(ansi.Cut(line, start, end))
	}
	return text.String()
}

func (p Preview) highlightSelection(view string) string {
	if p.selection.anchor == p.selection.end {
		return view
	}
	first, last := p.selection.bounds()
	style := lipgloss.NewStyle().Reverse(true)
	lines := strings.Split(view, "\n")
	offset := p.viewport.YOffset()
	for y := max(first.Y, offset); y <= min(last.Y, offset+len(lines)-1); y++ {
		line := &lines[y-offset]
		if start, end := selectionColumns(ansi.Strip(*line), y, first, last); start < end {
			*line = lipgloss.StyleRanges(*line, lipgloss.NewRange(start, end, style))
		}
	}
	return strings.Join(lines, "\n")
}

func (s previewSelection) bounds() (first, last image.Point) {
	first, last = s.anchor, s.end
	if first.Y > last.Y || (first.Y == last.Y && first.X > last.X) {
		first, last = last, first
	}
	return first, last
}

func selectionColumns(line string, row int, first, last image.Point) (start, end int) {
	line = strings.TrimRight(line, " ") // Omit viewport and Markdown padding.
	end = ansi.StringWidth(line)
	if row == first.Y {
		start = first.X
	}
	if row == last.Y {
		end = min(end, last.X+1)
	}
	if start >= end {
		return 0, 0
	}
	// Round outward to include wide graphemes touched by either endpoint.
	for column := 0; len(line) > 0 && column < end; {
		grapheme, width := ansi.FirstGraphemeCluster(line, ansi.GraphemeWidth)
		next := column + width
		if column < start && start < next {
			start = column
		}
		if next > end {
			end = next
		}
		column, line = next, line[len(grapheme):]
	}
	return start, end
}
