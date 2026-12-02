package tui

import (
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	divider      = " │ "
	dividerWidth = 3
	minPaneWidth = 12
)

// Splitter lays out two panes and tracks a mouse grab on their divider. The zero value uses the default split.
type Splitter struct {
	leftFraction float64
	grab         int // Offset into the divider plus one; zero means no active drag.
}

// SplitWidths returns the pane widths after reserving space for the divider.
func SplitWidths(width int) (left, right int) {
	return (Splitter{}).Widths(width)
}

// Widths returns the pane widths for the current divider position.
func (s Splitter) Widths(width int) (left, right int) {
	available := max(0, width-dividerWidth)
	left = width * 2 / 5
	if s.leftFraction != 0 {
		left = int(math.Round(s.leftFraction * float64(available)))
	}
	left = clampLeft(left, available)
	return left, available - left
}

func clampLeft(left, available int) int {
	minimum := min(minPaneWidth, available/2)
	return max(minimum, min(available-minimum, left))
}

// StartDrag grabs the divider if x is inside it.
func (s *Splitter) StartDrag(x, width int) {
	s.grab = 0
	left, right := s.Widths(width)
	if left > 0 && right > 0 && x >= left && x < left+dividerWidth {
		s.grab = x - left + 1
	}
}

// Drag moves the grabbed divider to x, keeping both panes usable.
func (s *Splitter) Drag(x, width int) {
	available := width - dividerWidth
	if s.grab == 0 || available < 2 {
		return
	}
	left := clampLeft(x-s.grab+1, available)
	if current, _ := s.Widths(width); left != current {
		s.leftFraction = float64(left) / float64(available)
	}
}

// EndDrag releases the divider and reports whether it was grabbed.
func (s *Splitter) EndDrag() bool {
	wasDragging := s.grab != 0
	s.grab = 0
	return wasDragging
}

// Split places already rendered list and preview lines side by side.
func Split(left []string, right string, width, height int) string {
	return (Splitter{}).Render(left, right, width, height)
}

// Render places already rendered lines in the current two-pane layout.
func (s Splitter) Render(left []string, right string, width, height int) string {
	leftWidth, rightWidth := s.Widths(width)
	if leftWidth < 1 || rightWidth < 1 || height < 1 {
		return ""
	}

	preview := strings.Split(right, "\n")
	lines := make([]string, height)
	for i := range lines {
		var row string
		if i < len(left) {
			row = ansi.Truncate(left[i], leftWidth, "…")
		}
		lines[i] = row + strings.Repeat(" ", leftWidth-ansi.StringWidth(row)) + divider
		if i < len(preview) {
			lines[i] += ansi.Truncate(preview[i], rightWidth, "…")
		}
	}
	return strings.Join(lines, "\n")
}
