package tui

import "slices"

// StatusBar displays caller-controlled segments at the bottom of a screen.
type StatusBar struct {
	segments []Cell
}

// SetSegments replaces the contents of the bar.
func (b *StatusBar) SetSegments(segments []Cell) {
	b.segments = slices.Clone(segments)
}

// View renders the bar as a single line of at most width columns.
func (b StatusBar) View(width int) string {
	return renderCells(b.segments, width, "›", true)
}
