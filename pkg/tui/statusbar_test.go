package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStatusBarReplacesSegments(t *testing.T) {
	var bar StatusBar
	bar.SetSegments([]Cell{{Text: "initial"}, {Text: "obsolete"}})
	if view := ansi.Strip(bar.View(32)); !strings.Contains(view, "obsolete") {
		t.Fatalf("initial segment not displayed: %q", view)
	}
	bar.SetSegments([]Cell{{Text: "updated"}})
	if view := ansi.Strip(bar.View(32)); strings.TrimSpace(view) != "updated" {
		t.Fatalf("old segments must not survive replacement: %q", view)
	}
}
