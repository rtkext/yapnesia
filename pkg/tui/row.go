package tui

import (
	"image/color"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Cell is a single styled field. A zero width uses the natural text width.
type Cell struct {
	Text       string
	Width      int
	Foreground color.Color
	Background color.Color
}

// RenderRow renders any number of cells into one terminal line.
func RenderRow(cells []Cell, width int) string {
	return renderCells(cells, width, " ", false)
}

func renderCells(cells []Cell, width int, separator string, padded bool) string {
	var out strings.Builder
	gaps := ansi.StringWidth(separator)
	for _, cell := range cells {
		text := singleLine(cell.Text)
		if padded {
			text = " " + text + " "
		}
		columns := cell.Width
		if columns <= 0 {
			columns = ansi.StringWidth(text)
		}
		if columns == 0 {
			continue
		}
		gap := 0
		if out.Len() != 0 {
			gap = gaps
		}
		columns = min(columns, width-gap)
		if columns <= 0 {
			break
		}
		if gap > 0 {
			out.WriteString(separator)
		}
		text = ansi.Truncate(text, columns, "…")
		style := lipgloss.NewStyle()
		if cell.Foreground != nil {
			style = style.Foreground(cell.Foreground)
		}
		if cell.Background != nil {
			style = style.Background(cell.Background)
		}
		out.WriteString(style.Render(text + strings.Repeat(" ", columns-ansi.StringWidth(text))))
		width -= columns + gap
	}
	return out.String()
}

func singleLine(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(terminalText(text), "\n", " "), "\t", " ")
}

func terminalText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, ansi.Strip(text))
}
