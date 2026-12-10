package tui

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
)

// ProgressBar renders a fraction from zero to one as a fixed-width, static bar.
func ProgressBar(width int, fraction float64, fill, track color.Color) string {
	width = max(0, width)
	if !(fraction > 0) {
		fraction = 0
	}
	filled := int(math.Round(min(1, fraction) * float64(width)))
	style := lipgloss.NewStyle()
	return style.Foreground(fill).Render(strings.Repeat("█", filled)) +
		style.Foreground(track).Background(track).Render(strings.Repeat("░", width-filled))
}

type ProgressSegment struct {
	Weight int64
	Color  color.Color
}

// StackedProgressBar divides a single bar among positive segment weights.
func StackedProgressBar(width int, segments []ProgressSegment) string {
	var total float64
	for _, segment := range segments {
		total += float64(max(0, segment.Weight))
	}
	if width <= 0 || total == 0 {
		return ""
	}
	var bar strings.Builder
	var sum float64
	var start int
	for _, segment := range segments {
		sum += float64(max(0, segment.Weight))
		end := int(math.Round(float64(width) * (sum / total)))
		if end > start {
			bar.WriteString(lipgloss.NewStyle().Foreground(segment.Color).Render(strings.Repeat("█", end-start)))
		}
		start = end
	}
	return bar.String()
}
