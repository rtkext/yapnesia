package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRenderRowStylesAndFits(t *testing.T) {
	fg, bg := lipgloss.Color("15"), lipgloss.Color("4")
	green, black := lipgloss.Color("2"), lipgloss.Color("0")
	got := RenderRow([]Cell{
		{Text: "界界", Foreground: fg, Background: bg},
		{Text: "READY", Foreground: green, Background: black},
	}, 8)
	if text := ansi.Strip(got); text != "界界 RE…" || ansi.StringWidth(got) != 8 {
		t.Fatalf("expected two cells fitting eight columns, got %q", text)
	}
	for _, want := range []string{
		lipgloss.NewStyle().Foreground(fg).Background(bg).Render("界界"),
		lipgloss.NewStyle().Foreground(green).Background(black).Render("RE…"),
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected independent style %q in %q", want, got)
		}
	}
}
