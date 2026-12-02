package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/viewport"
	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// BlockKind identifies the presentation of a transcript block.
type BlockKind uint8

const (
	BlockUser BlockKind = iota
	BlockAgent
	BlockTool
)

// Block is display data; only an Agent block's body is interpreted as Markdown.
type Block struct {
	Kind      BlockKind
	Label     string
	Timestamp string
	Body      string
}

// Preview displays a read-only transcript in a scrollable viewport.
type Preview struct {
	blocks   []Block
	viewport viewport.Model
	visible  bool
	expanded bool
}

// NewPreview returns an initially visible preview.
func NewPreview() Preview {
	return Preview{viewport: viewport.New(), visible: true}
}

// SetBlocks replaces the transcript and resets scrolling and tool expansion.
func (p *Preview) SetBlocks(blocks []Block) {
	p.expanded = false
	p.viewport.SetYOffset(0)
	p.RefreshBlocks(blocks)
}

// RefreshBlocks replaces the contents of the same transcript without resetting the viewport.
func (p *Preview) RefreshBlocks(blocks []Block) {
	p.blocks = slices.Clone(blocks)
	p.render()
}

// Resize rerenders the transcript from source when the width changes.
func (p *Preview) Resize(width, height int) {
	width, height = max(0, width), max(0, height)
	changed := width != p.viewport.Width() || p.viewport.Height() == 0
	p.viewport.SetWidth(width)
	p.viewport.SetHeight(height)
	if changed {
		p.render()
	}
	p.viewport.SetYOffset(p.viewport.YOffset())
}

// Toggle hides or shows the preview without resetting its position.
func (p *Preview) Toggle() {
	p.visible = !p.visible
	if p.visible {
		p.render()
	}
}

// ToggleTools shows or hides tool calls and output.
func (p *Preview) ToggleTools() {
	if p.visible {
		p.expanded = !p.expanded
		p.render()
	}
}

// ScrollPages scrolls the visible transcript by delta pages.
func (p *Preview) ScrollPages(delta int) {
	p.ScrollLines(delta * p.viewport.Height())
}

// ScrollLines scrolls the visible transcript by delta lines.
func (p *Preview) ScrollLines(delta int) {
	if p.visible {
		p.viewport.SetYOffset(p.viewport.YOffset() + delta)
	}
}

func (p Preview) Visible() bool { return p.visible }

func (p Preview) View() string {
	if !p.visible {
		return ""
	}
	return p.viewport.View()
}

func (p *Preview) render() {
	width := p.viewport.Width()
	if !p.visible || width < 1 || p.viewport.Height() < 1 {
		return
	}
	if len(p.blocks) == 0 {
		p.viewport.SetContent("No transcript")
		return
	}

	theme := styles.DarkStyleConfig
	var margin uint
	theme.Document.Margin = &margin
	markdown, _ := glamour.NewTermRenderer(glamour.WithStyles(theme), glamour.WithWordWrap(width))
	parts := make([]string, 0, len(p.blocks))
	for _, block := range p.blocks {
		if block.Kind == BlockTool && !p.expanded {
			continue
		}
		if rendered := renderBlock(block, width, markdown); rendered != "" {
			parts = append(parts, rendered)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "No transcript")
	}
	offset := p.viewport.YOffset()
	p.viewport.SetContent(strings.Join(parts, "\n\n"))
	p.viewport.SetYOffset(offset)
}

func renderBlock(block Block, width int, markdown *glamour.TermRenderer) string {
	body := terminalText(block.Body)
	if strings.TrimSpace(body) == "" {
		return ""
	}
	role := "User"
	switch block.Kind {
	case BlockAgent:
		role = "Agent"
	case BlockTool:
		role = "Tool"
	}
	label := role
	if name := singleLine(block.Label); name != "" {
		label += " · " + name
	}
	if ts := singleLine(block.Timestamp); ts != "" {
		label += " · " + ts
	}
	label = ansi.Truncate(label, width, "…")
	if block.Kind == BlockAgent && markdown != nil {
		if rendered, err := markdown.Render(body); err == nil {
			return lipgloss.NewStyle().Bold(true).Render(label) + "\n" + strings.Trim(rendered, "\n")
		}
	}
	body = ansi.Wrap(strings.ReplaceAll(body, "\t", "    "), width, "")
	if block.Kind == BlockUser {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Background(lipgloss.Color("236")).Width(width).Render(label + "\n" + body)
	}
	return lipgloss.NewStyle().Bold(true).Render(label) + "\n" + body
}
