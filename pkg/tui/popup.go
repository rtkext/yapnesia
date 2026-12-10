package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// RenderPopup places framed content over the center of the terminal view.
func RenderPopup(background, content string, width, height int) string {
	return RenderPopupWithBorder(background, content, width, height, lipgloss.Color("75"))
}

// RenderPopupWithBorder places framed content over the terminal view with the supplied border color.
func RenderPopupWithBorder(background, content string, width, height int, border color.Color) string {
	frame := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Border(lipgloss.RoundedBorder()).BorderForeground(border).
		Padding(0, 1).Render(content)
	popup := lipgloss.NewLayer(frame).Z(1)
	popup.X(max(0, (width-popup.Width())/2)).Y(max(0, (height-popup.Height())/2))
	layers := lipgloss.NewCompositor(lipgloss.NewLayer(background), popup)
	return lipgloss.NewCanvas(width, height).Compose(layers).Render()
}
