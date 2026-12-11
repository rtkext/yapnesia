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

	"yapnesia/internal/application/usecases"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/settings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestConfigEditsAndPersistsOrderedColumns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "yapnesia", "config.toml")
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	enterCommand(m, "config")
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Settings") || strings.Contains(got, "PREVIEW") {
		t.Fatalf("expected settings to replace both panes: %q", got)
	}
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, `[]`)
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 3})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "select at least one column") {
		t.Fatalf("invalid draft should keep the editor open with an error: %q", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	const reordered = `["project", "agent", "date"]`
	editSetting(m, reordered)
	pressSettingKey(m, tea.KeyEscape) // cancel field
	pressSettingKey(m, tea.KeyEscape) // close settings
	if got := ansi.Strip(m.View().Content); !strings.HasPrefix(strings.Join(strings.Fields(got), " "), "AGENT SESSION ") || !strings.Contains(got, "sample-session") || !strings.Contains(got, "Preview off") {
		t.Fatalf("cancel should return to the original layout: %q", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid or canceled draft created a config file: %v", err)
	}
	enterCommand(m, "config")
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, reordered)
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyEscape)
	assertColumnLayout(t, m, []string{"PROJECT", "AGENT", "DATE"})
	reopened := configModel(t)
	assertColumnLayout(t, reopened, []string{"PROJECT", "AGENT", "DATE"})
}

func TestConfigEditsTimeModeAndLayout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "yapnesia", "config.toml")
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 20})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "02-12-26 17:29") {
		t.Fatalf("expected the full default timestamp: %q", got)
	}
	enterCommand(m, "config")
	pressSettingKey(m, tea.KeyDown)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "unknown")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "date_mode must be timestamp or relative") {
		t.Fatalf("expected a rejected mode and the open editor: %q", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid draft wrote a file: %v", err)
	}
	editSetting(m, "relative")
	if tick := pressSettingKey(m, tea.KeyEnter); tick == nil {
		t.Fatal("relative mode with a DATE column should start the clock")
	}
	pressSettingKey(m, tea.KeyDown)
	pressSettingKey(m, tea.KeyEnter)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Go layout: 02-01-06") {
		t.Fatalf("expected the date editor to explain the required layout: %q", got)
	}
	editSetting(m, "2006/01/02 15:04:05")
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyEscape)
	m.Update(activityTick(time.Date(2026, 12, 2, 17, 34, 30, 0, time.Local)))
	view := func() string { return ansi.Strip(m.View().Content) }
	if got := view(); !strings.Contains(got, "5m ago") || !strings.Contains(got, "sample-session") || strings.Contains(got, "2026/12/02") {
		t.Fatalf("relative mode should show elapsed time and keep the session visible: %q", got)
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
	pressSettingKey(m, tea.KeyDown)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "timestamp")
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyEscape)
	if got := view(); !strings.Contains(got, "2026/12/02 17:29:30") {
		t.Fatalf("switching modes should retain and apply the custom format: %q", got)
	}
}

func TestLongDateLayoutKeepsSessionTitleVisible(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := configModel(t)
	enterCommand(m, "config")
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, `["date", "session"]`)
	pressSettingKey(m, tea.KeyEnter)
	moveDownSettings(m, 2)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "2006-01-02 15:04:05 "+strings.Repeat("long-layout-", 8))
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyEscape)
	lines := strings.SplitN(ansi.Strip(m.View().Content), "\n", 3)
	left, _, _ := strings.Cut(lines[1], "│")
	if !strings.Contains(left, "2026") || !strings.Contains(left, "sample") {
		t.Fatalf("expected clipped date and an identifiable session title: %q", left)
	}
}

func TestConfigPersistsQuotaWidgetToggle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := configModel(t)
	enterCommand(m, "config")
	moveDownSettings(m, 3)
	if got := ansi.Strip(m.View().Content); !strings.Contains(strings.Join(strings.Fields(got), " "), "› Quota widget Off") {
		t.Fatalf("expected the widget off by default: %q", got)
	}
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "true")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	data, err := os.ReadFile(filepath.Join(home, ".config", "yapnesia", "config.toml"))
	if err != nil || !strings.Contains(string(data), "quota_widget = true") {
		t.Fatalf("widget preference not persisted: %q, %v", data, err)
	}
	reopened := configModel(t)
	enterCommand(reopened, "config")
	moveDownSettings(reopened, 3)
	pressSettingKey(reopened, tea.KeyEnter)
	if got := ansi.Strip(reopened.View().Content); !strings.Contains(got, "Edit: Quota widget") || !strings.Contains(got, "true") {
		t.Fatalf("reopened config lost the widget preference: %q", got)
	}
}

func TestConfigDisablesNativeWidgetBeforeSynchronizing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	prefs := usecases.NewSettingsUseCase(settings.Repository{})
	synced := false
	m := newModel(t.Context(), RunOptions{Settings: prefs, SyncNativeWidget: func(ctx context.Context) error {
		enabled, err := prefs.WidgetEnabled(ctx)
		if err != nil || enabled {
			t.Fatalf("widget synchronized before opt-out was saved: %v, %v", enabled, err)
		}
		synced = true
		return nil
	}})
	enterCommand(m, "config")
	moveDownSettings(m, 4)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "false")
	deliver(t, m, pressSettingKey(m, tea.KeyEnter))
	if got := strings.Join(strings.Fields(ansi.Strip(m.View().Content)), " "); !synced || !strings.Contains(got, "macOS widget Off") {
		t.Fatalf("config did not apply native widget opt-out: %q", got)
	}
}

func TestPreviewStartsClosedAndRestoresLastChoice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	config := filepath.Join(home, ".config", "yapnesia", "config.toml")
	m := configModel(t)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Preview off") || strings.Contains(got, "Original body") || m.cancelPreviewPoll != nil {
		t.Fatalf("first launch should not load the preview: %q", got)
	}
	if _, err := os.Stat(config); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("first launch should not have written a preference: %v", err)
	}

	deliver(t, m, enterCommand(m, "p"))
	reopened := configModel(t)
	if got := ansi.Strip(reopened.View().Content); !strings.Contains(got, "Original body") || reopened.cancelPreviewPoll == nil {
		t.Fatalf("relaunch did not restore the open preview: %q", got)
	}
	// Saving the other settings must retain the remembered preview state.
	enterCommand(reopened, "config")
	pressSettingKey(reopened, tea.KeyEnter)
	editSetting(reopened, `["project", "agent"]`)
	reopened.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	reopened = configModel(t)
	if got := ansi.Strip(reopened.View().Content); !strings.Contains(got, "Original body") {
		t.Fatalf("editing settings lost the open preview: %q", got)
	}
	// The original TUI still has the old columns in memory.
	enterCommand(m, "p")
	// The other TUI can edit the table without saving its stale preview state.
	enterCommand(reopened, "config")
	pressSettingKey(reopened, tea.KeyEnter)
	pressSettingKey(reopened, tea.KeyEnter)
	closed := configModel(t)
	assertColumnLayout(t, closed, []string{"PROJECT", "AGENT"})
	if got := ansi.Strip(closed.View().Content); !strings.Contains(got, "Preview off") || strings.Contains(got, "Original body") || closed.cancelPreviewPoll != nil {
		t.Fatalf("relaunch did not restore the closed preview: %q", got)
	}
}

func configModel(t *testing.T) *model {
	t.Helper()
	entry := row("sample-session")
	entry.ModifiedAt = time.Date(2026, 12, 2, 17, 29, 30, 0, time.Local)
	m := newTestSessionModel(t.Context(), getSessions(func(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error) {
		return []entity.SessionMetadata{entry}, nil
	}), inspectSession(func(context.Context, entity.SessionRef) (entity.SessionInspection, error) {
		return transcript(entry, "assistant", "Original body"), nil
	}), usecases.NewSettingsUseCase(settings.Repository{}), usecases.SessionSearchUseCase{})
	if preview := deliver(t, m, m.Init()); preview != nil {
		deliver(t, m, preview)
	}
	return m
}

func testSettings(t *testing.T) usecases.SettingsUseCase {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	u := usecases.NewSettingsUseCase(settings.Repository{})
	if err := u.SavePreviewVisibility(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	return u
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
