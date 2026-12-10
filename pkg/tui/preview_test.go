package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPreviewRendersMarkdownAtPaneWidth(t *testing.T) {
	p := NewPreview()
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "**Agent reply** uses different line widths when the window changes.\n\n- first item\n- second item"}})
	nonEmpty := func(width int) int {
		t.Helper()
		p.Resize(width, 16)
		view := p.View()
		if !strings.Contains(ansi.Strip(view), "Agent reply") || strings.Contains(view, "**Agent reply**") {
			t.Fatalf("expected formatted Markdown: %q", view)
		}
		n := 0
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("line exceeds %d columns: %q", width, line)
			}
			if strings.TrimSpace(ansi.Strip(line)) != "" {
				n++
			}
		}
		return n
	}
	if wide, narrow := nonEmpty(64), nonEmpty(24); narrow <= wide {
		t.Fatalf("expected more wrapped rows at 24 columns, got %d wide, %d narrow", wide, narrow)
	}
}

func TestPreviewRendersMarkdownTableWithCellContents(t *testing.T) {
	p := NewPreview()
	p.Resize(40, 16)
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "Checks:\n\n| Scenario | Result |\n| --- | --- |\n| Стенд N=5 | Passed |\n\nDone."}})
	view := ansi.Strip(p.View())
	if strings.Contains(view, "<table") || !strings.Contains(view, "Checks:") || !strings.Contains(view, "Done.") {
		t.Fatalf("expected a terminal table between the surrounding paragraphs: %q", view)
	}
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "Стенд N=5") && strings.Contains(line, "Passed") {
			return
		}
	}
	t.Fatalf("expected both cells to be visible on the same row: %q", view)
}

func TestPreviewTogglesToolOutputAndStripsControlSequences(t *testing.T) {
	p := NewPreview()
	p.Resize(48, 12)
	p.SetBlocks([]Block{
		{Kind: BlockTool, Label: "go test · ok", Body: "\x1b[2Jcalled once"},
		{Kind: BlockTool, Label: "empty tool", Body: "\x1b[2J \t"},
	})
	if text := ansi.Strip(p.View()); strings.Contains(text, "go test · ok") || strings.Contains(text, "called once") {
		t.Fatalf("collapsed tool should not be rendered: %q", text)
	}
	p.ToggleTools()
	if view := p.View(); !strings.Contains(ansi.Strip(view), "called once") || strings.Contains(view, "\x1b[2J") || strings.Contains(view, "empty tool") {
		t.Fatalf("expected plain expanded tool output: %q", view)
	}
}

func TestPreviewScrollResetsOnSessionChange(t *testing.T) {
	p := NewPreview()
	p.Resize(40, 4)
	transcript := func(first string) []Block {
		return []Block{{Kind: BlockUser, Body: first + strings.Repeat("\ncontinued", 20)}}
	}
	p.SetBlocks(transcript("first start"))
	p.ScrollPages(1)
	if text := ansi.Strip(p.View()); strings.Contains(text, "first start") || !strings.Contains(text, "continued") {
		t.Fatalf("expected the next page: %q", text)
	}
	p.SetBlocks(transcript("second start"))
	if text := ansi.Strip(p.View()); !strings.Contains(text, "second start") {
		t.Fatalf("expected a different transcript to start at the top: %q", text)
	}
}

func TestPreviewRefreshPreservesScrollAndToolExpansion(t *testing.T) {
	p := NewPreview()
	p.Resize(40, 4)
	blocks := []Block{
		{Kind: BlockUser, Body: "first line\nmore\nmore\nmore"},
		{Kind: BlockTool, Label: "shell", Body: "tool is expanded"},
	}
	p.SetBlocks(blocks)
	p.ToggleTools()
	p.ScrollPages(1)
	p.RefreshBlocks(append(blocks, Block{Kind: BlockUser, Body: "live update"}))
	if view := ansi.Strip(p.View()); strings.Contains(view, "first line") || !strings.Contains(view, "tool is expanded") {
		t.Fatalf("refresh reset the preview state: %q", view)
	}
}
