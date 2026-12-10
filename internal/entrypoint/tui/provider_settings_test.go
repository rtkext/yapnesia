package tui

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"yapnesia/internal/domain/entity"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type settingsProvidersFixture struct {
	startup    entity.ProviderSettings
	startupErr error
	saved      entity.ProviderSettings
	probes     []context.Context
}

func (f *settingsProvidersFixture) Startup() entity.ProviderStartupSettings {
	return entity.ProviderStartupSettings{Paths: f.startup, Err: f.startupErr}
}

func (f *settingsProvidersFixture) Load(context.Context) (entity.ProviderSettings, error) {
	return maps.Clone(f.saved), nil
}

func (f *settingsProvidersFixture) Save(_ context.Context, source entity.SessionSource, paths entity.ProviderPaths) (entity.ProviderPaths, error) {
	if paths.SessionsPath == "relative" {
		return entity.ProviderPaths{}, errors.New("history path must be absolute or start with ~/")
	}
	f.saved[source] = paths
	return paths, nil
}

func (f *settingsProvidersFixture) Inspect(ctx context.Context, source entity.SessionSource, paths entity.ProviderPaths) entity.ProviderInstallation {
	f.probes = append(f.probes, ctx)
	if source == entity.SessionSourceAntigravity {
		return entity.ProviderInstallation{SessionsPath: "/fixture/catalog"}
	}
	out := entity.ProviderInstallation{Binary: paths.Binary, SessionsPath: paths.SessionsPath, Version: "fixture-codex 1.0"}
	if out.Binary == "" {
		out.BinaryError = "CLI not found"
		out.Version = ""
	}
	if out.SessionsPath == "" {
		out.SessionsPath = "/fixture/default-history"
	}
	return out
}

func providerSettingsModel(t *testing.T, startup entity.ProviderSettings) (*model, *settingsProvidersFixture) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m := configModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	m.sessionSources = []entity.SessionSource{entity.SessionSourceCodex, entity.SessionSourceAntigravity}
	fixture := &settingsProvidersFixture{startup: startup, saved: maps.Clone(startup)}
	m.providers.useCase = fixture
	return m, fixture
}

func pressSettingKey(m *model, code rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return cmd
}

func runProviderSettingsCommands(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, next := range batch {
			runProviderSettingsCommands(m, next)
		}
		return
	}
	_, next := m.Update(msg)
	runProviderSettingsCommands(m, next)
}

func moveDownSettings(m *model, count int) {
	for range count {
		pressSettingKey(m, tea.KeyDown)
	}
}

func TestProviderSettingsRestartTracksSuccessfulSaveAndReset(t *testing.T) {
	m, _ := providerSettingsModel(t, entity.ProviderSettings{
		entity.SessionSourceCodex: {Binary: "/fixture/bin/codex"},
	})
	deliver(t, m, enterCommand(m, "p"))
	runProviderSettingsCommands(m, enterCommand(m, "config"))
	assertView := func(present, absent string) {
		t.Helper()
		got := ansi.Strip(m.View().Content)
		if !strings.Contains(got, present) || (absent != "" && strings.Contains(got, absent)) {
			t.Fatalf("want %q, not %q, in rendered settings:\n%s", present, absent, got)
		}
	}
	assertView("fixture-codex 1.0", "restart required")
	assertView("/fixture/default-history  ·  Auto", "")
	assertView("/fixture/bin/codex  ·  Manual", "")
	moveDownSettings(m, 5)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "relative")
	runProviderSettingsCommands(m, pressSettingKey(m, tea.KeyEnter))
	assertView("history path must be absolute or start with ~/", "restart required")
	editSetting(m, "/fixture/manual-history")
	assertView("/fixture/manual-history", "restart required")
	runProviderSettingsCommands(m, pressSettingKey(m, tea.KeyEnter))
	assertView("/fixture/manual-history  ·  Manual", "Edit: Sessions path")
	assertView("restart required", "")
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 20})
	assertView("restart required", "")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	assertView("Session table", "F2")
	deliver(t, m, pressSettingKey(m, tea.KeyEscape))
	assertView("Original body", "Settings")
	if m.cancelPreviewPoll == nil {
		t.Fatal("leaving config should resume live preview polling")
	}

	runProviderSettingsCommands(m, enterCommand(m, "config"))
	assertView("restart required", "")
	moveDownSettings(m, 5)
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "")
	runProviderSettingsCommands(m, pressSettingKey(m, tea.KeyEnter))
	assertView("/fixture/default-history  ·  Auto", "restart required")
	assertView("/fixture/bin/codex  ·  Manual", "")
}

func TestConfigRecheckCancelsOlderProbesAndRefreshesAllGroups(t *testing.T) {
	m, f := providerSettingsModel(t, entity.ProviderSettings{})
	checks := deliver(t, m, enterCommand(m, "config"))
	batch := checks().(tea.BatchMsg)
	stale := batch[0]()
	if len(f.probes) != 1 {
		t.Fatalf("expected one delayed probe: %d", len(f.probes))
	}
	f.saved[entity.SessionSourceCodex] = entity.ProviderPaths{Binary: "/fixture/new-codex"}
	runProviderSettingsCommands(m, pressSettingKey(m, tea.KeyF5))
	if f.probes[0].Err() != context.Canceled {
		t.Fatal("recheck must cancel the previous probe")
	}
	m.Update(stale)
	got := ansi.Strip(m.View().Content)
	_, desktop, _ := strings.Cut(got, "Antigravity")
	if !strings.Contains(got, "/fixture/new-codex") || !strings.Contains(got, "restart required") || strings.Contains(got, "CLI not found") {
		t.Fatalf("an old probe must not overwrite the current provider settings:\n%s", got)
	}
	if !strings.Contains(desktop, "/fixture/catalog") || strings.Contains(desktop, "Binary") || strings.Contains(desktop, "Version") {
		t.Fatalf("desktop provider must not show CLI controls:\n%s", got)
	}
}

func TestConfigRequiresRestartAfterRepairingStartupConfig(t *testing.T) {
	m, f := providerSettingsModel(t, entity.ProviderSettings{})
	f.startupErr = errors.New("unreadable config at startup")
	runProviderSettingsCommands(m, enterCommand(m, "config"))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "restart required") {
		t.Fatalf("repairing the config should require a restart even when both path maps are empty: %q", got)
	}
}

func TestConfigScrollsToDesktopHistoryAndCancelsFieldEdit(t *testing.T) {
	m, f := providerSettingsModel(t, entity.ProviderSettings{})
	runProviderSettingsCommands(m, enterCommand(m, "config"))
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "CLI not found") || !strings.Contains(got, "/fixture/default-history") {
		t.Fatalf("missing CLI shouldn't hide the history path:\n%s", got)
	}
	m.Update(tea.WindowSizeMsg{Width: 55, Height: 6})
	moveDownSettings(m, 6)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "› Sessions path") || !strings.Contains(got, "/fixture/catalog") || strings.Count(got, "\n") != 5 {
		t.Fatalf("expected the last selected row to remain visible in a short terminal:\n%s", got)
	}
	pressSettingKey(m, tea.KeyEnter)
	editSetting(m, "/fixture/unsaved-desktop")
	pressSettingKey(m, tea.KeyEscape)
	if got := ansi.Strip(m.View().Content); strings.Contains(got, "unsaved-desktop") || !strings.Contains(got, "/fixture/catalog") {
		t.Fatalf("cancel must close only the editor and leave the saved value intact:\n%s", got)
	}
	if f.saved[entity.SessionSourceAntigravity] != (entity.ProviderPaths{}) {
		t.Fatalf("cancel saved a draft: %v", f.saved)
	}
}

func TestConfigShowsTableAndProvidersInOneWindow(t *testing.T) {
	m, _ := providerSettingsModel(t, entity.ProviderSettings{})
	enterCommand(m, "config")
	got := ansi.Strip(m.View().Content)
	for _, want := range []string{"Settings", "Session table", "Columns", "Codex", "Antigravity"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in the same settings window:\n%s", want, got)
		}
	}
	if strings.Contains(got, "F2") {
		t.Fatalf("settings should not require switching pages:\n%s", got)
	}
	pressSettingKey(m, tea.KeyEnter)
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Edit: Columns") || !strings.Contains(got, "Session table") {
		t.Fatalf("expected a field editor over the settings list:\n%s", got)
	}
}
