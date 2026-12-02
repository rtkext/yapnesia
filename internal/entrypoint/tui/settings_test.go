package tui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ass/internal/application/usecases"
	"ass/internal/domain/entity"
	"ass/internal/infrastructure/settings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestConfigEditsAndPersistsOrderedColumns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "ass", "config.toml")
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	enterCommand(m, "config")
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Settings") || strings.Contains(got, "PREVIEW") {
		t.Fatalf("expected settings to replace both panes: %q", got)
	}
	editSetting(m, `[]`)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 3})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "select at least one column") {
		t.Fatalf("invalid draft should keep the editor open with an error: %q", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	const reordered = `["project", "agent", "date"]`
	editSetting(m, reordered)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := ansi.Strip(m.View().Content); !strings.HasPrefix(strings.Join(strings.Fields(got), " "), "AGENT SESSION ") || !strings.Contains(got, "Original body") {
		t.Fatalf("cancel should return to the original layout: %q", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid or canceled draft created a config file: %v", err)
	}
	enterCommand(m, "config")
	editSetting(m, reordered)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	assertColumnLayout(t, m, []string{"PROJECT", "AGENT", "DATE"})
	reopened := configModel(t)
	assertColumnLayout(t, reopened, []string{"PROJECT", "AGENT"})
}

func TestConfigEditsTimeModeAndLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "ass", "config.toml")
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 20})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "02-12-26 17:29") {
		t.Fatalf("expected the full default timestamp: %q", got)
	}
	enterCommand(m, "config")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	editSetting(m, "unknown")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "date_mode must be timestamp or relative") {
		t.Fatalf("expected a rejected mode and the open editor: %q", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid draft wrote a file: %v", err)
	}
	editSetting(m, "relative")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	editSetting(m, "2006/01/02 15:04:05")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if _, tick := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); tick == nil {
		t.Fatal("relative mode with a DATE column should start the clock")
	}
	m.Update(activityTick(time.Date(2026, 12, 2, 17, 34, 30, 0, time.Local)))
	view := func() string { return ansi.Strip(m.View().Content) }
	if got := view(); !strings.Contains(got, "5m ago") || !strings.Contains(got, "Original body") || strings.Contains(got, "2026/12/02") {
		t.Fatalf("relative mode should show elapsed time and keep the preview: %q", got)
	}
	m.Update(activityTick(time.Date(2026, 12, 2, 17, 35, 30, 0, time.Local)))
	if got := view(); !strings.Contains(got, "6m ago") {
		t.Fatalf("elapsed time should update on a clock tick: %q", got)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(saved), `date_mode = "relative"`) || !strings.Contains(string(saved), `date_format = "2006/01/02 15:04:05"`) {
		t.Fatalf("time settings not persisted together: %q, %v", saved, err)
	}
	enterCommand(m, "config")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	editSetting(m, "timestamp")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := view(); !strings.Contains(got, "2026/12/02 17:29:30") {
		t.Fatalf("switching modes should retain and apply the custom format: %q", got)
	}
}

func TestLongDateLayoutKeepsSessionTitleVisible(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := configModel(t)
	enterCommand(m, "config")
	editSetting(m, `["date", "session"]`)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	editSetting(m, "2006-01-02 15:04:05 "+strings.Repeat("long-layout-", 8))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	lines := strings.SplitN(ansi.Strip(m.View().Content), "\n", 3)
	left, _, _ := strings.Cut(lines[1], "│")
	if !strings.Contains(left, "2026") || !strings.Contains(left, "sample") {
		t.Fatalf("expected clipped date and an identifiable session title: %q", left)
	}
}

func configModel(t *testing.T) *model {
	t.Helper()
	entry := row("sample-session")
	entry.ModifiedAt = time.Date(2026, 12, 2, 17, 29, 30, 0, time.Local)
	m := newModel(t.Context(), getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		return []entity.SessionMetadata{entry}, nil
	}), inspectSession(func(context.Context, entity.SessionRef) (entity.SessionInspection, error) {
		return transcript(entry, "assistant", "Original body"), nil
	}), usecases.NewSettingsUseCase(settings.Repository{}), usecases.SessionSearchUseCase{})
	loadInitialSession(t, m)
	return m
}

func testSettings(t *testing.T) usecases.SettingsUseCase {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return usecases.NewSettingsUseCase(settings.Repository{})
}

func enterCommand(m *model, command string) tea.Cmd {
	for _, r := range ":" + command {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func editSetting(m *model, value string) {
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: value})
}

func assertColumnLayout(t *testing.T, m *model, headings []string) {
	t.Helper()
	lines := strings.SplitN(ansi.Strip(m.View().Content), "\n", 3)
	header, _, _ := strings.Cut(lines[0], "│")
	if strings.Join(strings.Fields(header), " ") != strings.Join(headings, " ") {
		t.Fatalf("expected headings %q in order, got %q", headings, header)
	}
	values, _, _ := strings.Cut(lines[1], "│")
	if !strings.Contains(values, "demo-repo Codex") || strings.Contains(values, "sample-session") {
		t.Fatalf("expected row values to match the reordered columns, got %q", values)
	}
}
