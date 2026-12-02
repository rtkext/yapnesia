package tui

import (
	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type getSessions func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error)

func (f getSessions) Execute(ctx context.Context, source entity.SessionSource) ([]entity.SessionMetadata, error) {
	return f(ctx, source)
}

type inspectSession func(context.Context, entity.SessionRef) (entity.SessionInspection, error)

func (f inspectSession) Execute(ctx context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
	return f(ctx, ref)
}

func (f inspectSession) Refresh(ctx context.Context, ref entity.SessionRef, revision string) (*entity.SessionInspection, error) {
	got, err := f(ctx, ref)
	if err != nil || got.Revision == revision {
		return nil, err
	}
	return &got, nil
}

func row(id string) entity.SessionMetadata {
	return entity.SessionMetadata{
		Ref: entity.SessionRef{Source: entity.SessionSourceCodex, ID: id},
		CWD: "/work/demo-repo", SizeBytes: 2048, Title: id,
	}
}

func transcript(metadata entity.SessionMetadata, role, text string) entity.SessionInspection {
	return entity.SessionInspection{Metadata: metadata, Entries: []entity.SessionEntry{
		{Kind: entity.SessionEntryMessage, Role: role, Text: text},
	}}
}

func testModel(t *testing.T, sessions ...entity.SessionInspection) *model {
	t.Helper()
	return newModel(t.Context(), getSessions(func(_ context.Context, source entity.SessionSource) ([]entity.SessionMetadata, error) {
		if source != entity.SessionSourceCodex {
			t.Fatalf("unexpected source %q", source)
		}
		list := make([]entity.SessionMetadata, len(sessions))
		for i, session := range sessions {
			list[i] = session.Metadata
		}
		return list, nil
	}), inspectSession(func(_ context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
		for _, session := range sessions {
			if session.Metadata.Ref == ref {
				return session, nil
			}
		}
		t.Fatalf("unexpected inspection for %+v", ref)
		return entity.SessionInspection{}, nil
	}), testSettings(t), usecases.SessionSearchUseCase{})
}

func deliver(t *testing.T, m *model, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a pending read")
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		// Run only the catalog read, without waiting for its sibling timer.
		msg = batch[0]()
	}
	_, next := m.Update(msg)
	return next
}

func loadInitialSession(t *testing.T, m *model) {
	t.Helper()
	deliver(t, m, deliver(t, m, m.Init()))
}

func TestMovingSelectionChangesPreview(t *testing.T) {
	m := testModel(t, transcript(row("first"), "assistant", "First body"), transcript(row("second"), "assistant", "Second body"))
	loadInitialSession(t, m)
	if !strings.Contains(ansi.Strip(m.View().Content), "First body") {
		t.Fatal("first item should be previewed initially")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	deliver(t, m, cmd)
	if content := ansi.Strip(m.View().Content); !strings.Contains(content, "Second body") || strings.Contains(content, "First body") {
		t.Fatalf("expected only the second preview, got %q", content)
	}
}

func TestPreviewPollStopsWhenHiddenAndRefreshesOnReopen(t *testing.T) {
	selected := row("selected")
	selected.ModifiedAt = time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	current := transcript(selected, "assistant", "Original body")
	current.Revision = "original"
	reads := 0
	m := newModel(t.Context(), getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		return []entity.SessionMetadata{selected}, nil
	}), inspectSession(func(_ context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
		if ref != selected.Ref {
			t.Fatalf("unexpected refresh for %+v", ref)
		}
		reads++
		return current, nil
	}), testSettings(t), usecases.SessionSearchUseCase{})
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	timer := deliver(t, m, deliver(t, m, m.Init()))
	if timer == nil {
		t.Fatal("opening the preview did not arm a poll")
	}

	current = transcript(selected, "assistant", "First live update")
	current.Revision = "first update"
	current.Metadata.ModifiedAt = selected.ModifiedAt.Add(time.Hour)
	_, refresh := m.Update(previewPoll{id: m.inspectionID})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Original body") {
		t.Fatalf("a pending refresh should not hide the preview: %q", view)
	}
	timer = deliver(t, m, refresh)
	if view := ansi.Strip(m.View().Content); reads != 2 || !strings.Contains(view, "First live update") || !strings.Contains(view, "01-12-26 13:00") {
		t.Fatalf("live update missing: %d reads, view=%q", reads, view)
	}
	if timer == nil {
		t.Fatal("completed refresh did not arm the next poll")
	}

	stale := previewPoll{id: m.inspectionID}
	cmd := enterCommand(m, "p")
	if cmd != nil || timer() != nil {
		t.Fatal("hiding the preview did not cancel its scheduled poll")
	}
	_, cmd = m.Update(stale)
	if cmd != nil || reads != 2 {
		t.Fatal("a tick while hidden scheduled a refresh")
	}

	current = transcript(selected, "assistant", "Latest after reopening")
	current.Revision = "reopened"
	cmd = enterCommand(m, "p")
	_, staleCmd := m.Update(stale)
	if staleCmd != nil {
		t.Fatal("a stale tick from the hidden preview scheduled another refresh")
	}
	deliver(t, m, cmd)
	if view := ansi.Strip(m.View().Content); reads != 3 || !strings.Contains(view, "Latest after reopening") {
		t.Fatalf("reopened preview should refresh immediately: %d reads, view=%q", reads, view)
	}

	_, pending := m.Update(previewPoll{id: m.inspectionID})
	enterCommand(m, "p")
	deliver(t, m, pending)
	if reads != 3 {
		t.Fatal("a canceled refresh read the transcript while hidden")
	}
}

func TestCatalogRefreshKeepsSelectionAndPreviewAcrossReordering(t *testing.T) {
	first, second := row("first"), row("second")
	first.StartedAt = time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local)
	first.ModifiedAt = time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	m := testModel(t, transcript(first, "assistant", "Original body"), transcript(second, "assistant", "Other body"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)

	newest := row("newest")
	_, cmd := m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{newest, second, first}})
	view := ansi.Strip(m.View().Content)
	if cmd != nil || !strings.Contains(view, "3/3") || !strings.Contains(view, "Original body") {
		t.Fatalf("reorder should keep the selected transcript, got command=%v view=%q", cmd != nil, view)
	}
	if !strings.Contains(view, "01-12-26 12:00") || strings.Contains(view, "25-11-26") {
		t.Fatalf("DATE should show the activity date, got %q", view)
	}
}

func TestCatalogPollKeepsLastListOnFailureAndRetries(t *testing.T) {
	first := row("first")
	calls := 0
	m := newModel(t.Context(), getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		calls++
		switch calls {
		case 1:
			return []entity.SessionMetadata{first}, nil
		case 2:
			return nil, errors.New("unreadable store")
		default:
			return []entity.SessionMetadata{row("new"), first}, nil
		}
	}), inspectSession(func(_ context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
		if ref != first.Ref {
			t.Fatalf("unexpected selection change: %+v", ref)
		}
		return transcript(first, "assistant", "Original body"), nil
	}), testSettings(t), usecases.SessionSearchUseCase{})
	loadInitialSession(t, m)

	for _, want := range []string{"1/1", "2/2"} {
		_, cmd := m.Update(sessionsPoll{})
		if next := deliver(t, m, cmd); next != nil {
			t.Fatal("poll should not reload an unchanged transcript")
		}
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, want) || !strings.Contains(view, "Original body") {
			t.Fatalf("want %s and preserved preview after polling, got %q", want, view)
		}
	}
	if calls != 3 {
		t.Fatalf("want initial catalog read and two polls, got %d calls", calls)
	}
}

func TestHidingPreviewWidensListAndKeepsStatus(t *testing.T) {
	m := testModel(t, transcript(row("session"), "user", "Right pane content"))
	loadInitialSession(t, m)
	shown := ansi.Strip(m.View().Content)
	if !strings.Contains(shown, "Right pane content") || strings.Contains(shown, "demo-repo") {
		t.Fatalf("expected compact list with preview open: %q", shown)
	}
	enterCommand(m, "p")
	view := strings.Split(ansi.Strip(m.View().Content), "\n")
	if text := strings.Join(view, "\n"); !strings.Contains(text, "demo-repo") || strings.Contains(text, "Right pane content") {
		t.Fatalf("expected full-width list with no preview: %q", text)
	}
	if footer := view[len(view)-1]; !strings.Contains(footer, "1/1") || !strings.Contains(footer, "Preview off") {
		t.Fatalf("expected status bar at the bottom: %q", footer)
	}
}

func TestBrowseFooterShowsStatusWithoutHotkeyHints(t *testing.T) {
	m := testModel(t, transcript(row("session"), "user", "Example"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	view := ansi.Strip(m.View().Content)
	footer := view[strings.LastIndexByte(view, '\n')+1:]
	if !strings.Contains(footer, "1/1") || !strings.Contains(footer, "Preview on") ||
		strings.Contains(footer, "Tab focus") || strings.Contains(footer, "q quit") || strings.Contains(footer, ":config") {
		t.Fatalf("expected status only, got %q", footer)
	}
}

func TestBrowseKeysDoNotRunCommands(t *testing.T) {
	m := testModel(t, transcript(row("session"), "user", "Example"))
	loadInitialSession(t, m)
	before := m.View().Content
	for _, key := range []rune{'q', tea.KeyEscape, 'p'} {
		if _, cmd := m.Update(tea.KeyPressMsg{Code: key}); cmd != nil || m.View().Content != before {
			t.Errorf("browse key %q ran an action without the command line", key)
		}
	}
	if cmd := enterCommand(m, "q"); cmd == nil || cmd() != tea.Quit() {
		t.Fatal(":q should quit")
	}
}

func TestTabRoutesArrowsToFocusedPane(t *testing.T) {
	m := scrollableModel(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "focus: preview") ||
		strings.Contains(view, "first opening") || strings.Contains(view, "second transcript") {
		t.Fatalf("expected the first transcript to scroll without changing selection: %q", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "first opening") {
		t.Fatal("up arrow should scroll back toward the start")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	deliver(t, m, cmd)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "second transcript") {
		t.Fatal("down arrow should select the next session after returning focus to the list")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	enterCommand(m, "p")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if cmd != nil {
		t.Fatal("selection with a hidden preview must not read the transcript")
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "1/2") || !strings.Contains(view, "focus: list") {
		t.Fatal("hidden preview must not retain or take keyboard focus")
	}
	cmd = enterCommand(m, "p")
	deliver(t, m, cmd)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "first opening") || strings.Contains(view, "second transcript") {
		t.Fatal("reopening must load the current selection")
	}
}

func TestWheelScrollsOnlyOverPreviewWithoutMovingFocus(t *testing.T) {
	m := scrollableModel(t)
	if m.View().MouseMode == tea.MouseModeNone {
		t.Fatal("mouse wheel capture must be enabled while preview is visible")
	}
	for _, event := range []tea.MouseWheelMsg{
		{X: 2, Y: 4, Button: tea.MouseWheelDown},
		{X: 60, Y: 23, Button: tea.MouseWheelDown},
	} {
		m.Update(event)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "first opening") {
		t.Fatal("wheel outside the preview body must not scroll it")
	}
	m.Update(tea.MouseWheelMsg{X: 60, Y: 4, Button: tea.MouseWheelDown})
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "first opening") || !strings.Contains(view, "focus: list") {
		t.Fatal("wheel over preview should scroll it without moving keyboard focus")
	}
	m.Update(tea.MouseWheelMsg{X: 60, Y: 4, Button: tea.MouseWheelUp})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "first opening") {
		t.Fatal("wheel up should scroll back to the start")
	}
}

func TestSelectionStaysCenteredUntilListHitsAnEdge(t *testing.T) {
	sessions := make([]entity.SessionInspection, 11)
	for i := range sessions {
		sessions[i] = transcript(row(fmt.Sprintf("session-%02d", i+1)), "user", "Example")
	}
	m := testModel(t, sessions...)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 7})
	loadInitialSession(t, m)
	enterCommand(m, "p")
	assertWindow := func(first, selected, last string, position int) {
		t.Helper()
		lines := strings.Split(ansi.Strip(m.View().Content), "\n")
		if !strings.Contains(lines[1], first) || !strings.Contains(lines[5], last) ||
			!strings.HasPrefix(lines[position], ">") || !strings.Contains(lines[position], selected) {
			t.Fatalf("expected %s–%s with %s selected at row %d: %q", first, last, selected, position, lines)
		}
	}
	assertWindow("session-01", "session-01", "session-05", 1)
	for range 5 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	assertWindow("session-04", "session-06", "session-08", 3)
	for range 5 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	assertWindow("session-07", "session-11", "session-11", 5)
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	assertWindow("session-07", "session-10", "session-11", 4)
}

func TestDraggingDividerResizesPreviewAndKeepsMouseHitTestingAligned(t *testing.T) {
	m := testModel(t, transcript(row("first"), "user", "First transcript extends past the new width"), transcript(row("second"), "user", "Second transcript"))
	loadInitialSession(t, m)
	view := func() string { return ansi.Strip(m.View().Content) }
	divider := func() int {
		header, _, _ := strings.Cut(view(), "\n")
		left, _, found := strings.Cut(header, "│")
		if !found {
			t.Fatalf("no divider in %q", header)
		}
		return ansi.StringWidth(left)
	}
	start := divider()
	m.Update(tea.MouseClickMsg{X: start, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 52, Y: 2, Button: tea.MouseLeft})
	if got := divider(); got != 52 {
		t.Fatalf("divider should follow the mouse from %d to 52, got %d", start, got)
	}
	m.Update(tea.MouseReleaseMsg{X: 52, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 60, Y: 2, Button: tea.MouseLeft})
	if divider() != 52 || !strings.Contains(view(), "focus: list") || !strings.Contains(view(), "past the new width") {
		t.Fatalf("releasing the divider should keep its position, selection and focus and reflow the text: %q", view())
	}

	// This column was in the preview before the drag, and now belongs to the list.
	_, cmd := m.Update(tea.MouseClickMsg{X: 44, Y: 2, Button: tea.MouseLeft})
	deliver(t, m, cmd)
	if !strings.Contains(view(), "Second transcript") {
		t.Fatalf("click in the widened list did not select the row: %q", view())
	}
	enterCommand(m, "p")
	deliver(t, m, enterCommand(m, "p"))
	if divider() != 52 {
		t.Fatal("reopening the preview should keep the resized split")
	}
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	if got := divider(); got != 105 {
		t.Fatalf("resizing the terminal should keep the chosen split proportion, got divider at %d", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	m.Update(tea.MouseClickMsg{X: 52, Y: 0, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: 79, Y: 0, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 79, Y: 0, Button: tea.MouseLeft})
	if !strings.Contains(strings.SplitN(view(), "\n", 2)[0], "PREVIEW") {
		t.Fatal("dragging to the edge should keep the preview usable")
	}
}

func TestClickFocusesPaneAndSelectsVisibleRow(t *testing.T) {
	sessions := make([]entity.SessionInspection, 7)
	for i := range sessions {
		sessions[i] = transcript(row(fmt.Sprintf("session-%d", i+1)), "user", fmt.Sprintf("transcript %d", i+1))
	}
	m := testModel(t, sessions...)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 6})
	loadInitialSession(t, m)
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(lines) != 6 || !strings.Contains(lines[0], "AGENT") || !strings.Contains(lines[0], "PREVIEW") {
		t.Fatalf("expected the pane headers on the first row: %q", lines)
	}
	for range 6 {
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		deliver(t, m, cmd)
	}

	_, cmd := m.Update(tea.MouseClickMsg{X: 60, Y: 0, Button: tea.MouseLeft})
	if view := ansi.Strip(m.View().Content); cmd != nil || !strings.Contains(view, "focus: preview") || !strings.Contains(view, "transcript 7") {
		t.Fatalf("click in preview should focus it without a new inspection: %q", view)
	}
	_, cmd = m.Update(tea.MouseClickMsg{X: 3, Y: 1, Button: tea.MouseLeft})
	deliver(t, m, cmd)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "focus: list") || !strings.Contains(view, "transcript 4") {
		t.Fatalf("top visible row of scrolled list should select session 4: %q", view)
	}

	enterCommand(m, "p")
	if m.View().MouseMode == tea.MouseModeNone {
		t.Fatal("the full-width list must still receive mouse clicks")
	}
	_, cmd = m.Update(tea.MouseClickMsg{X: 60, Y: 1, Button: tea.MouseLeft})
	if view := ansi.Strip(m.View().Content); cmd != nil || !strings.Contains(view, "2/7") || !strings.Contains(view, "focus: list") {
		t.Fatalf("full-width row should accept clicks without reading hidden preview: %q", view)
	}
}

func scrollableModel(t *testing.T) *model {
	t.Helper()
	m := testModel(t, transcript(row("first"), "user", "first opening"+strings.Repeat("\ncontinued", 30)),
		transcript(row("second"), "user", "second transcript"))
	loadInitialSession(t, m)
	return m
}

func TestStaleInspectionDoesNotReplaceNewSelection(t *testing.T) {
	first, second := row("first"), row("second")
	var canceled bool
	started, release := make(chan struct{}), make(chan struct{})
	m := newModel(t.Context(),
		getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
			return []entity.SessionMetadata{first, second}, nil
		}),
		inspectSession(func(ctx context.Context, ref entity.SessionRef) (entity.SessionInspection, error) {
			if ref == first.Ref {
				close(started)
				<-release
				canceled = ctx.Err() != nil
				return transcript(first, "assistant", "outdated body"), nil
			}
			return transcript(second, "assistant", "current body"), nil
		}), testSettings(t), usecases.SessionSearchUseCase{})
	old := deliver(t, m, m.Init())
	late := make(chan tea.Msg, 1)
	go func() { late <- old() }()
	<-started
	_, current := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	close(release)
	m.Update(<-late)
	if got := ansi.Strip(m.View().Content); !canceled || !strings.Contains(got, "Loading transcript") || strings.Contains(got, "outdated body") {
		t.Fatalf("superseded inspection canceled=%v view=%q", canceled, got)
	}
	deliver(t, m, current)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "current body") || strings.Contains(got, "outdated body") {
		t.Fatalf("current transcript not shown: %q", got)
	}
}

func TestCatalogShowsUnknownCountUntilInspection(t *testing.T) {
	m := testModel(t, transcript(row("first"), "user", "first transcript"), entity.SessionInspection{Metadata: row("empty-session")})
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	initial := deliver(t, m, m.Init())
	fields := func(id string) []string {
		t.Helper()
		for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(line, id) {
				return strings.Fields(line)
			}
		}
		t.Fatalf("missing row %q", id)
		return nil
	}
	wantFields := func(id, count string) {
		t.Helper()
		text := strings.Join(fields(id), " ")
		if !strings.Contains(text, "demo-repo "+count+" 2 KiB") {
			t.Fatalf("row %q count=%q: %s", id, count, text)
		}
	}
	wantFields("first", "—")
	wantFields("empty-session", "—")
	deliver(t, m, initial)
	wantFields("first", "1")
	wantFields("empty-session", "—")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	deliver(t, m, cmd)
	wantFields("empty-session", "0")
}

func TestEmptyOrFailedCatalogDoesNotStartInspection(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "empty", want: "No sessions"},
		{name: "failed", err: errors.New("unreadable store"), want: "Could not load sessions:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel(t.Context(), getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
				return nil, tc.err
			}), inspectSession(func(context.Context, entity.SessionRef) (entity.SessionInspection, error) {
				t.Fatal("catalog without sessions started an inspection")
				return entity.SessionInspection{}, nil
			}), testSettings(t), usecases.SessionSearchUseCase{})
			if next := deliver(t, m, m.Init()); next != nil {
				t.Fatal("catalog without sessions should not schedule a read")
			}
			if got := ansi.Strip(m.View().Content); !strings.Contains(got, tc.want) {
				t.Fatalf("want %q in %q", tc.want, got)
			}
		})
	}
}

func TestSelectedToolOutputShowsOnlyNonemptyEntriesWhenExpanded(t *testing.T) {
	m := testModel(t, entity.SessionInspection{Metadata: row("session"), Entries: []entity.SessionEntry{
		{Kind: entity.SessionEntryToolCall, ToolName: "shell", CallID: "call-1", Text: "ls"},
		{Kind: entity.SessionEntryToolResult, CallID: "call-1", Text: "fixture.txt"},
		{Kind: entity.SessionEntryToolCall, ToolName: "empty-exec", CallID: "call-2", Text: "{ }"},
		{Kind: entity.SessionEntryToolResult, CallID: "call-2", Text: "null"},
		{Kind: entity.SessionEntryToolCall, ToolName: "lookup", CallID: "call-3", Text: "\t "},
		{Kind: entity.SessionEntryToolResult, CallID: "call-3", Text: "lookup-output"},
	}})
	loadInitialSession(t, m)
	m.Update(tea.KeyPressMsg{Code: 'o', Text: "o"})
	if view := ansi.Strip(m.View().Content); strings.Contains(view, "Tool ·") || strings.Contains(view, "fixture.txt") {
		t.Fatalf("bare o should leave tools collapsed: %q", view)
	}
	enterCommand(m, "o")
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "shell result") || !strings.Contains(view, "fixture.txt") ||
		!strings.Contains(view, "lookup result") || !strings.Contains(view, "lookup-output") || strings.Contains(view, "empty-exec") {
		t.Fatalf("expanded tools should show named output without empty rows: %q", view)
	}
}

func TestTranscriptHidesPreambleButPreservesUserText(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"standalone", "# AGENTS.md instructions\n\n<INSTRUCTIONS>rules</INSTRUCTIONS>\n<environment_context>workspace</environment_context>", ""},
		{"bundled", "# AGENTS.md instructions for /repo\n<INSTRUCTIONS>rules</INSTRUCTIONS>\n<environment_context>setup</environment_context>\n\nFix the login bug", "Fix the login bug"},
		{"user-context", "<user_instructions>setup</user_instructions>\nContinue", "Continue"},
		{"embedded-literal", "Explain <environment_context>example</environment_context>", "Explain <environment_context>example</environment_context>"},
		{"ordinary-heading", "# AGENTS.md instructions\nReview this document", "# AGENTS.md instructions\nReview this document"},
		{"unclosed", "<environment_context>quoted example", "<environment_context>quoted example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, count := transcriptBlocks([]entity.SessionEntry{{Kind: entity.SessionEntryMessage, Role: "user", Text: tc.raw}})
			if tc.want == "" {
				if len(blocks) != 0 || count != 0 {
					t.Fatalf("context-only record should not appear or count: %+v, %d", blocks, count)
				}
			} else if len(blocks) != 1 || count != 1 || blocks[0].Body != tc.want {
				t.Fatalf("want one user block %q, got %+v, %d", tc.want, blocks, count)
			}
		})
	}
}

func TestSessionColumnShowsDescriptionsAndMarksOnlySubagents(t *testing.T) {
	main, worker, unnamed := row("uuid-of-main"), row("uuid-of-worker"), row("uuid-of-unnamed")
	main.Title = "Plan the migration"
	worker.Title, worker.IsSubagent = "Review the cache", true
	unnamed.Title = ""
	m := testModel(t, transcript(main, "user", "First content"), transcript(worker, "assistant", "Second content"), transcript(unnamed, "user", "Third content"))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	loadInitialSession(t, m)
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Plan the migration", "[s] Review the cache", "No prompt"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in %q", want, view)
		}
	}
	if strings.Contains(view, "[m]") {
		t.Fatalf("main sessions should not have a type marker: %q", view)
	}
	if strings.Contains(view, "uuid-of-") {
		t.Fatalf("unexpected native ID in screen: %q", view)
	}
}
