package tui

import (
	"context"
	"strings"
	"testing"

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type testLinkHost struct{ file, web, text string }

func (h *testLinkHost) ReadText(_ context.Context, path string) (string, bool, error) {
	h.file = path
	if h.text != "" {
		return h.text, false, nil
	}
	return "a\nb\nLinked file contents\nd\n", false, nil
}

func (h *testLinkHost) OpenWeb(_ context.Context, address string) error {
	h.web = address
	return nil
}

func TestPreviewLinksOpensFileOnLeftAndWebInBrowser(t *testing.T) {
	m := testModel(t, transcript(row("current-session"), "assistant", "Current transcript. [Source](src/main.go:3) and [Web](https://example.test/guide)."))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	host := &testLinkHost{text: "file opening\nb\nLinked file contents\n" + strings.Repeat("middle\n", 30) + "file ending\n"}
	m.links.opener = usecases.NewPreviewLinkUseCase(host)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	view := func() string { return ansi.Strip(m.View().Content) }
	left := func() string {
		var lines []string
		for _, row := range strings.Split(view(), "\n") {
			if text, _, found := strings.Cut(row, "│"); found {
				lines = append(lines, text)
			}
		}
		return strings.Join(lines, "\n")
	}
	m.Update(enter)
	if got := left(); !strings.Contains(got, "LINKS") || !strings.Contains(got, "Source") || !strings.Contains(got, "https://example.test/guide") || host.file != "" || host.web != "" {
		t.Fatalf("expected the picker without performing any action: %q, %+v", got, host)
	}
	_, cmd := m.Update(enter)
	deliver(t, m, cmd)
	if got := left(); !strings.Contains(got, "FILE main.go") || !strings.Contains(got, "> 3  Linked file contents") || strings.Contains(got, "current-session") || host.file != "/work/demo-repo/src/main.go" || !strings.Contains(view(), "Current transcript.") {
		t.Fatalf("expected the linked file on the left with its line selected: %q, %+v", got, host)
	}
	m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	if got := left(); !strings.Contains(got, "file ending") || strings.Contains(got, "file opening") {
		t.Fatalf("G should jump to the end of the linked file: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
	if got := left(); !strings.Contains(got, "file opening") || strings.Contains(got, "file ending") {
		t.Fatalf("gg should jump to the start of the linked file: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := left(); !strings.Contains(got, "current-session") || strings.Contains(got, "Linked file contents") || !strings.Contains(view(), "focus: preview") {
		t.Fatalf("Esc should restore catalog and preview focus: %q", view())
	}
	m.Update(enter)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd = m.Update(enter)
	deliver(t, m, cmd)
	if host.web != "https://example.test/guide" || !strings.Contains(left(), "current-session") || !strings.Contains(view(), "Current transcript.") {
		t.Fatalf("web link should launch and close the picker: %q, %+v", view(), host)
	}
}

func TestPreviewLinksDoesNotApplyAnOpenResultAfterEscape(t *testing.T) {
	m := testModel(t, transcript(row("current-session"), "assistant", "[Source](main.go)"))
	loadInitialSession(t, m)
	m.links.opener = usecases.NewPreviewLinkUseCase(&testLinkHost{})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected pending file open")
	}
	late := cmd()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(late)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "current-session") || strings.Contains(got, "Linked file contents") {
		t.Fatalf("late completion changed restored view: %q", got)
	}
}

func TestPreviewMouseClickOpensFileAndWebLinksButOnlyFocusesOrdinaryText(t *testing.T) {
	m := testModel(t, transcript(row("current-session"), "assistant", "Ordinary text. [FileLink](src/main.go:3) and [WebLink](https://example.test/web)."))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	host := &testLinkHost{}
	m.links.opener = usecases.NewPreviewLinkUseCase(host)
	view := func() string { return ansi.Strip(m.View().Content) }
	click := func(needle string) tea.Cmd {
		t.Helper()
		mouse := previewCell(t, m, needle)
		m.Update(tea.MouseClickMsg(mouse))
		_, cmd := m.Update(tea.MouseReleaseMsg(mouse))
		return cmd
	}
	if cmd := click("Ordinary text"); cmd != nil || !strings.Contains(view(), "focus: preview") {
		t.Fatal("plain text click should only focus the preview")
	}
	deliver(t, m, click("FileLink"))
	if !strings.Contains(view(), "FILE main.go") || !strings.Contains(view(), ">3  Linked file contents") || host.file != "/work/demo-repo/src/main.go" {
		t.Fatalf("click did not open the correct file on the left: %q, %+v", view(), host)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	deliver(t, m, click("WebLink"))
	if host.web != "https://example.test/web" || !strings.Contains(view(), "current-session") || strings.Contains(view(), "Linked file contents") {
		t.Fatalf("click should open a web URL and return to the catalog: %q, %+v", view(), host)
	}
}

func TestDraggingPreviewSelectsTextInsteadOfOpeningLink(t *testing.T) {
	m := testModel(t, transcript(row("current-session"), "assistant", "Ordinary **text**. [FileLink](src/main.go:3)\n\nВ界 конец."))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	start := previewCell(t, m, "FileLink")
	end := previewCell(t, m, "界")
	end.X++ // The second cell of a wide character selects that whole character.
	if _, cmd := m.Update(tea.MouseClickMsg(start)); cmd != nil {
		t.Fatal("pressing a link must not open it before knowing whether this is a drag")
	}
	m.Update(tea.MouseMotionMsg(end))
	if !strings.Contains(m.View().Content, "\x1b[7mFileLink") {
		t.Fatal("expected the selected link text to be highlighted during the drag")
	}
	if _, cmd := m.Update(tea.MouseReleaseMsg(end)); cmd != nil {
		t.Fatal("dragging over a link must not open it")
	}
	_, copy := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	want := tea.SetClipboard("FileLink /src/main.go:3\n\nВ界")()
	if copy == nil {
		t.Fatal("expected a clipboard command")
	}
	if got := copy(); got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if strings.Contains(m.View().Content, "\x1b[7mFileLink") {
		t.Fatal("Esc should clear the highlight")
	}
	if _, copy := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"}); copy != nil {
		t.Fatal("Esc should also clear the text that y can copy")
	}
}

func previewCell(t *testing.T, m *model, needle string) tea.Mouse {
	t.Helper()
	view := ansi.Strip(m.View().Content)
	for y, line := range strings.Split(view, "\n") {
		left, right, found := strings.Cut(line, "│ ")
		if i := strings.Index(right, needle); found && i >= 0 {
			return tea.Mouse{X: ansi.StringWidth(left) + 2 + ansi.StringWidth(right[:i]), Y: y, Button: tea.MouseLeft}
		}
	}
	t.Fatalf("did not find %q in preview: %q", needle, view)
	return tea.Mouse{}
}

func TestPreviewLinksWaitsForTranscriptAndCancelsWhenSessionIsRemoved(t *testing.T) {
	old, next := row("old-session"), row("replacement-session")
	m := testModel(t, transcript(old, "assistant", "[Source](main.go)"), transcript(next, "assistant", "Second session content"))
	host := &testLinkHost{}
	m.links.opener = usecases.NewPreviewLinkUseCase(host)
	preview := deliver(t, m, m.Init())
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	m.Update(enter)
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "No links in this preview") {
		t.Fatalf("should not open an empty picker while loading: %q", view)
	}
	deliver(t, m, preview)
	m.Update(enter)
	_, open := m.Update(enter)
	if open == nil {
		t.Fatal("expected a pending open")
	}
	_, replacement := m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{next}})
	deliver(t, m, replacement)
	deliver(t, m, open)
	if view := ansi.Strip(m.View().Content); host.file != "" || !strings.Contains(view, "replacement-session") || strings.Contains(view, "Linked file contents") {
		t.Fatalf("removed session should not keep or open its links: %q, %+v", view, host)
	}
}
