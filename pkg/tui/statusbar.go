package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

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

// ViewWithRight renders additional segments against the right edge.
func (b StatusBar) ViewWithRight(width int, segments []Cell) string {
	for len(segments) > 0 {
		right := renderCells(segments, width, "›", true)
		space := width - ansi.StringWidth(right)
		if space >= 8 { // Keep the session count readable on narrow terminals.
			left := b.View(space - 1)
			return left + strings.Repeat(" ", space-ansi.StringWidth(left)) + right
		}
		segments = segments[:len(segments)-1]
	}
	return b.View(width)
}
