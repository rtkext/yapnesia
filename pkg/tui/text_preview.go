package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
)

// TextPreview is a scrollable, line-numbered view of local text.
type TextPreview struct {
	viewport viewport.Model
	lines    int
}

// NewTextPreview opens text with the requested one-based line in view, if present.
func NewTextPreview(text string, line, width, height int) TextPreview {
	p := TextPreview{viewport: viewport.New(viewport.WithWidth(max(0, width)), viewport.WithHeight(max(0, height)))}
	if text == "" {
		p.viewport.SetContent("Empty file")
		return p
	}
	text = strings.ReplaceAll(terminalText(text), "\t", "    ")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	p.lines = len(lines)
	digits := len(strconv.Itoa(p.lines))
	for i, body := range lines {
		marker := ' '
		if i+1 == line {
			marker = '>'
		}
		lines[i] = fmt.Sprintf("%c%*d  %s", marker, digits, i+1, body)
	}
	p.viewport.SetContentLines(lines)
	if p.ContainsLine(line) {
		p.viewport.SetYOffset(line - 1)
	}
	return p
}

func (p TextPreview) ContainsLine(line int) bool { return line > 0 && line <= p.lines }

func (p *TextPreview) Resize(width, height int) {
	p.viewport.SetWidth(max(0, width))
	p.viewport.SetHeight(max(0, height))
	p.viewport.SetYOffset(p.viewport.YOffset())
	p.viewport.SetXOffset(p.viewport.XOffset())
}

func (p *TextPreview) ScrollLines(delta int) { p.viewport.SetYOffset(p.viewport.YOffset() + delta) }

// ScrollToEdge jumps to the start or end of the file.
func (p *TextPreview) ScrollToEdge(end bool) { scrollToEdge(&p.viewport, end) }

func (p *TextPreview) ScrollColumns(delta int) { p.viewport.SetXOffset(p.viewport.XOffset() + delta) }

func (p TextPreview) View() string { return p.viewport.View() }
