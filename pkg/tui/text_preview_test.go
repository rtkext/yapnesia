package tui

import (
	"strings"
	"testing"
)

func TestTextPreviewShowsRequestedLineAndSanitizesTerminalControls(t *testing.T) {
	p := NewTextPreview("one\r\ntwo\nthree\nfour\n\x1b[31mchosen\x1b[0m\x07\nsix\nseven", 5, 24, 2)
	view := p.View()
	if !strings.Contains(view, ">5  chosen") || strings.ContainsAny(view, "\x1b\x07\r") || strings.Contains(view, "one") {
		t.Fatalf("expected the requested line without terminal control characters: %q", view)
	}
	if !p.ContainsLine(7) || p.ContainsLine(8) {
		t.Fatal("unexpected line range")
	}
	p.ScrollLines(1)
	if got := p.View(); !strings.Contains(got, "seven") {
		t.Fatalf("file viewport should scroll: %q", got)
	}
}
