package tui

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
)

// BlockKind identifies the presentation of a transcript block.
type BlockKind uint8

const (
	BlockUser BlockKind = iota
	BlockAgent
	BlockTool
)

// Block is display data; Agent blocks normally interpret their bodies as Markdown.
type Block struct {
	Kind      BlockKind
	Label     string
	Timestamp string
	Body      string
	Plain     bool // Render a literal fragment without its surrounding Markdown context.
}

// Preview displays a read-only transcript in a scrollable viewport.
type Preview struct {
	blocks    []Block
	rendered  []string
	linkSpans map[int][]linkSpan
	viewport  viewport.Model
	selection previewSelection
	visible   bool
	expanded  bool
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
	previous := p.blocks
	p.blocks = slices.Clone(blocks)
	p.render(previous)
}

// Resize rerenders the transcript from source when the width changes.
func (p *Preview) Resize(width, height int) {
	width, height = max(0, width), max(0, height)
	changed := width != p.viewport.Width() || p.viewport.Height() == 0
	p.viewport.SetWidth(width)
	p.viewport.SetHeight(height)
	if changed {
		p.render(nil)
	}
	p.viewport.SetYOffset(p.viewport.YOffset())
}

// Toggle hides or shows the preview without resetting its position.
func (p *Preview) Toggle() {
	p.visible = !p.visible
	p.render(nil)
}

// ToggleTools shows or hides tool calls and output.
func (p *Preview) ToggleTools() {
	if p.visible {
		p.expanded = !p.expanded
		p.render(nil)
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

// FocusBlock scrolls to the start of one source block, expanding tools if the
// target is a collapsed tool block.
func (p *Preview) FocusBlock(index int) {
	if !p.visible || index < 0 || index >= len(p.blocks) {
		return
	}
	if p.blocks[index].Kind == BlockTool && !p.expanded {
		p.ToggleTools()
	}
	if index >= len(p.rendered) || p.rendered[index] == "" {
		return
	}
	offset := 0
	for _, block := range p.rendered[:index] {
		if block != "" {
			offset += strings.Count(block, "\n") + 2
		}
	}
	p.viewport.SetYOffset(offset)
}

// ScrollToEdge jumps to the start or end of the visible transcript.
func (p *Preview) ScrollToEdge(end bool) {
	if p.visible {
		scrollToEdge(&p.viewport, end)
	}
}

func scrollToEdge(v *viewport.Model, end bool) {
	if end {
		v.GotoBottom()
	} else {
		v.GotoTop()
	}
}

func (p Preview) Visible() bool { return p.visible }

func (p Preview) View() string {
	if !p.visible {
		return ""
	}
	return p.highlightSelection(p.viewport.View())
}

func (p *Preview) render(previous []Block) {
	p.ClearSelection()
	cached := p.rendered
	p.rendered = nil
	width := p.viewport.Width()
	if !p.visible || width < 1 || p.viewport.Height() < 1 {
		return
	}
	if len(p.blocks) == 0 {
		p.linkSpans = nil
		p.viewport.SetContent("No transcript")
		return
	}

	markdown := previewMarkdown(width)
	p.rendered = make([]string, len(p.blocks))
	parts := make([]string, 0, len(p.blocks))
	for i, block := range p.blocks {
		if block.Kind == BlockTool && !p.expanded {
			continue
		}
		// shortcut: only reuse blocks at the same position; measure before adding move detection.
		var rendered string
		if i < len(previous) && i < len(cached) && block == previous[i] {
			rendered = cached[i]
		} else {
			rendered = renderBlock(block, width, markdown)
		}
		p.rendered[i] = rendered
		if rendered != "" {
			parts = append(parts, rendered)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "No transcript")
	}
	offset := p.viewport.YOffset()
	content, links := indexRenderedLinks(strings.Join(parts, "\n\n"))
	p.linkSpans = links
	p.viewport.SetContent(content)
	p.viewport.SetYOffset(offset)
}

func renderBlock(block Block, width int, markdown goldmark.Markdown) string {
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
	if block.Kind == BlockAgent && !block.Plain && markdown != nil {
		if rendered, err := renderPreviewMarkdown(markdown, body); err == nil {
			return lipgloss.NewStyle().Bold(true).Render(label) + "\n" + strings.Trim(rendered, "\n")
		}
	}
	body = ansi.Wrap(strings.ReplaceAll(body, "\t", "    "), width, "")
	if block.Kind == BlockUser {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Background(lipgloss.Color("236")).Width(width).Render(label + "\n" + body)
	}
	return lipgloss.NewStyle().Bold(true).Render(label) + "\n" + body
}
