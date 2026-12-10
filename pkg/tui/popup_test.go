package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestPopupUsesTerminalBackgroundAndPreservesContentColors(t *testing.T) {
	const width, height = 20, 7
	background := strings.Repeat(strings.Repeat("x", width)+"\n", height-1) + strings.Repeat("x", width)
	accent := lipgloss.NewStyle().Background(lipgloss.Color("22")).Render("track")
	view := RenderPopup(background, "Label\n"+accent, width, height)
	canvas := lipgloss.NewCanvas(width, height).Compose(lipgloss.NewLayer(view))

	if label := canvas.CellAt(7, 2); label.Content != "L" || label.Style.Bg != nil {
		t.Fatalf("popup label should use the terminal background, got %q with background %v", label.Content, label.Style.Bg)
	}
	if padding := canvas.CellAt(6, 2); padding.Content != " " || padding.Style.Bg != nil {
		t.Fatalf("popup padding should cover the underlying text without a tint, got %q with background %v", padding.Content, padding.Style.Bg)
	}
	if track := canvas.CellAt(7, 3); track.Content != "t" || track.Style.Bg == nil {
		t.Fatalf("explicit content background was lost: %q with background %v", track.Content, track.Style.Bg)
	}
}
