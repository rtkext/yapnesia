package tui

import (
	"testing"

	"charm.land/lipgloss/v2"
)

func TestStackedProgressBarDistributesRoundingAcrossSegments(t *testing.T) {
	first, second, third := lipgloss.Color("75"), lipgloss.Color("114"), lipgloss.Color("189")
	bar := StackedProgressBar(5, []ProgressSegment{{1, first}, {0, lipgloss.Color("236")}, {1, second}, {1, third}})
	style := lipgloss.NewStyle()
	want := style.Foreground(first).Render("██") + style.Foreground(second).Render("█") + style.Foreground(third).Render("██")
	if bar != want {
		t.Fatalf("want bar %q, got %q", want, bar)
	}
}
