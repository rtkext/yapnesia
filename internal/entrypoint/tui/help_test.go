package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestHelpScrollsAndReturnsToTheSamePreview(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	deliver(t, m, enterCommand(m, "p"))
	pressSettingKey(m, tea.KeyTab)
	view := func() string { return ansi.Strip(m.View().Content) }
	before := view()
	if !strings.Contains(before, "Original body") || !strings.Contains(before, "focus: preview") {
		t.Fatalf("expected the preview to be focused: %q", before)
	}
	enterCommand(m, "help")
	if got := view(); !strings.Contains(got, "Navigation") || !strings.Contains(got, "Tab") {
		t.Fatalf("help did not open: %q", got)
	}
	for range 8 {
		pressSettingKey(m, tea.KeyPgDown)
	}
	if got := view(); !strings.Contains(got, ":delete") || !strings.Contains(got, ":q") {
		t.Fatalf("could not scroll to the final commands: %q", got)
	}
	pressSettingKey(m, tea.KeyEscape)
	if got := view(); got != before {
		t.Fatalf("closing help changed the browser: %q", got)
	}
}
