package tui

import (
	"errors"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type testResumeProvider struct{}

func (testResumeProvider) Source() entity.SessionSource { return entity.SessionSourceCodex }
func (testResumeProvider) ResumeCommand(id string) (entity.ResumeCommand, error) {
	return entity.ResumeCommand{Executable: "test-agent", Args: []string{"resume", id}}, nil
}

func TestResumePickerCopiesOrQuitsOnlyAfterPreflight(t *testing.T) {
	m := testModel(t, transcript(row("session-id"), "user", "Selected transcript"))
	loadInitialSession(t, m)
	m.resume.useCase = usecases.NewResumeUseCase([]ports.Cmd{testResumeProvider{}})
	prepared, launched := 0, 0
	m.resume.prepare = func(command entity.ResumeCommand) (func() error, error) {
		prepared++
		if command.Dir != "/work/demo-repo" || command.Executable != "test-agent" || strings.Join(command.Args, " ") != "resume session-id" {
			t.Fatalf("wrong session handed to launcher: %+v", command)
		}
		if prepared == 1 {
			return nil, errors.New("test-agent not found")
		}
		return func() error { launched++; return nil }, nil
	}
	view := func() string { return ansi.Strip(m.View().Content) }
	key := func(code rune) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: code})
		return cmd
	}

	key(tea.KeyEnter)
	if got := view(); !strings.Contains(got, "Resume CLI") || !strings.Contains(got, "Copy resume") {
		t.Fatalf("Enter on list must open the resume selector: %q", got)
	}
	key(tea.KeyDown)
	copyCommand := key(tea.KeyEnter)
	if copyCommand == nil || copyCommand() != tea.SetClipboard("cd -P /work/demo-repo && test-agent resume session-id")() {
		t.Fatal("Copy resume should send the command to the clipboard")
	}
	if got := view(); strings.Contains(got, "Resume CLI") || !strings.Contains(got, "Selected transcript") || prepared != 0 {
		t.Fatalf("copy must return to the session without preparing a launch: %q", got)
	}

	enterCommand(m, "resume")
	if cmd := key(tea.KeyEnter); cmd != nil || !strings.Contains(view(), "test-agent not found") || m.resume.launch != nil {
		t.Fatal("missing executable should keep the selector open, not quit")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 5})
	if got := view(); !strings.Contains(got, "Copy resume") || !strings.Contains(got, "test-agent not found") {
		t.Fatalf("short popup should still offer copy after failed launch: %q", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key(tea.KeyEscape)
	if strings.Contains(view(), "Resume CLI") {
		t.Fatal("Esc should close the selector")
	}

	enterCommand(m, "resume")
	quit := key(tea.KeyEnter)
	if quit == nil || quit() != tea.Quit() || launched != 0 || m.resume.launch == nil {
		t.Fatal("Resume CLI should quit first and leave a prepared launch for the entrypoint")
	}
}

func TestResumePickerDoesNotOfferSubagentActions(t *testing.T) {
	child := row("subagent-session")
	child.IsSubagent = true // An ungrouped subagent is still not a primary session.
	m := testModel(t, transcript(child, "user", "Subagent transcript"))
	loadInitialSession(t, m)
	m.resume.useCase = usecases.NewResumeUseCase([]ports.Cmd{testResumeProvider{}})
	m.resume.prepare = func(entity.ResumeCommand) (func() error, error) {
		t.Fatal("a subagent must not reach CLI preflight")
		return nil, nil
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	for _, open := range []func(){
		func() { m.Update(enter) },
		func() { enterCommand(m, "resume") },
	} {
		open()
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "resume is only available for main sessions") ||
			strings.Contains(view, "Resume CLI") || strings.Contains(view, "Copy resume") {
			t.Fatalf("the subagent selector should explain the restriction without offering any action: %q", view)
		}
		if _, cmd := m.Update(enter); cmd != nil {
			t.Fatal("Enter must not resume or copy a subagent command")
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	}
}

func TestResumePickerClosesWhenItsSessionChanges(t *testing.T) {
	first := row("first")
	next := row("replacement")
	moved := first
	moved.CWD = "/work/new-project"
	reclassified := first
	reclassified.IsSubagent = true
	for _, tc := range []struct {
		name       string
		row        entity.SessionMetadata
		transcript string
	}{
		{"removed", next, "Next transcript"},
		{"moved", moved, "First transcript"},
		{"reclassified", reclassified, "First transcript"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel(t, transcript(first, "user", "First transcript"), transcript(next, "user", "Next transcript"))
			loadInitialSession(t, m)
			m.resume.useCase = usecases.NewResumeUseCase([]ports.Cmd{testResumeProvider{}})
			enterCommand(m, "resume")
			if _, cmd := m.Update(sessionsLoaded{sessions: []entity.SessionMetadata{tc.row}}); cmd != nil {
				deliver(t, m, cmd)
			}
			if view := ansi.Strip(m.View().Content); strings.Contains(view, "Resume CLI") || !strings.Contains(view, tc.transcript) {
				t.Fatalf("resume selector outlived its session or project directory: %q", view)
			}
		})
	}
}
