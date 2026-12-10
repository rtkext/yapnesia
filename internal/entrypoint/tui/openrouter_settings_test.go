package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/openrouter"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"go.uber.org/fx"
)

func TestOpenRouterKeyEditorMasksAndSaves(t *testing.T) {
	m, path := openRouterConfigFixture(t)
	assertKeySettingsView(t, m, "Environment", "restart required")
	moveDownSettings(m, 4)
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyTab)
	const key = "fixture-secret-never-rendered"
	m.Update(tea.PasteMsg{Content: key})
	assertKeySettingsView(t, m, "Type: Management API key", key)
	assertKeySettingsView(t, m, "********", key)
	pressSettingKey(m, tea.KeyEscape)
	if _, err := os.Stat(path); !os.IsNotExist(err) || m.settings.input.Value() != "" {
		t.Fatal("cancelling must discard the input without writing it")
	}

	pressSettingKey(m, tea.KeyEnter)
	assertKeySettingsView(t, m, "Type: API key", "Type: Management API key")
	pressSettingKey(m, tea.KeyTab)
	m.Update(tea.PasteMsg{Content: key})
	pressSettingKey(m, tea.KeyEnter)
	assertKeySettingsView(t, m, "Saved locally", key)
	assertKeySettingsView(t, m, "Management API key", "restart required")
	if m.quota.fundsReader.Kind() != entity.OpenRouterManagementKey || m.settings.input.Value() != "" {
		t.Fatal("saving must install the management reader and clear the edit buffer")
	}
	pressSettingKey(m, tea.KeyEnter)
	assertKeySettingsView(t, m, "Blank = remove saved key", "*")
	pressSettingKey(m, tea.KeyEnter)
	assertKeySettingsView(t, m, "Environment", "restart required")
	if m.quota.fundsReader.Kind() != entity.OpenRouterAPIKey {
		t.Fatal("blank save must immediately restore the environment reader")
	}
}

func TestOpenRouterKeyEditorReportsSaveFailure(t *testing.T) {
	m, path := openRouterConfigFixture(t)
	before := m.quota.fundsReader
	// A directory at the key path makes the atomic replacement fail.
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	moveDownSettings(m, 4)
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyTab)
	const key = "fixture-secret-on-error"
	m.Update(tea.PasteMsg{Content: key})
	pressSettingKey(m, tea.KeyEnter)
	assertKeySettingsView(t, m, "Could not save: cannot write OpenRouter key file", key)
	pressSettingKey(m, tea.KeyEscape)
	assertKeySettingsView(t, m, "Environment", "restart required")
	if m.quota.fundsReader != before {
		t.Fatal("a failed save must leave the active reader in place")
	}
}

func TestQuotaSwitchDiscardsThePreviousKeyReading(t *testing.T) {
	m, _ := openRouterConfigFixture(t)
	m.settings.table.QuotaWidget = true // The old :usage result can still arrive after Esc.
	m.quota.fundsReader = readKeyBudgetFunc(func(context.Context) (entity.OpenRouterFunds, error) {
		value := 123.45
		return entity.OpenRouterFunds{RemainingUSD: &value}, nil
	})
	calls := 0
	m.settings.openRouterKeys = settingsWithFunds{m.settings.openRouterKeys, accountFundsFixture(func(context.Context) (entity.OpenRouterFunds, error) {
		calls++
		value := -7.5
		return entity.OpenRouterFunds{RemainingUSD: &value}, nil
	})}
	pressSettingKey(m, tea.KeyEscape)
	old := enterCommand(m, "usage")()
	pressSettingKey(m, tea.KeyEscape)
	enterCommand(m, "config")
	moveDownSettings(m, 4)
	pressSettingKey(m, tea.KeyEnter)
	pressSettingKey(m, tea.KeyTab)
	m.Update(tea.PasteMsg{Content: "fixture-new-account"})
	if cmd := pressSettingKey(m, tea.KeyEnter); cmd != nil || calls != 0 {
		t.Fatal("saving the key must not initiate a network refresh")
	}
	pressSettingKey(m, tea.KeyEscape)
	enterCommand(m, "usage")
	_, refresh := m.Update(old)
	if got := ansi.Strip(m.View().Content); strings.Contains(got, "123.45") {
		t.Fatal("late budget result from the old key must not appear")
	}
	if refresh == nil {
		t.Fatal("opening :usage must fetch the new reader once the old read finishes")
	}
	deliver(t, m, refresh)
	assertKeySettingsView(t, m, "OpenRouter account balance: -$7.50", "123.45")
	if calls != 1 {
		t.Fatalf("new reader called %d times; want once", calls)
	}
}

type settingsWithFunds struct {
	ports.OpenRouterKeySettings
	reading ports.OpenRouterFundsRepository
}

func (s settingsWithFunds) Save(ctx context.Context, kind entity.OpenRouterKeyKind, value string) (ports.OpenRouterKeyStatus, ports.OpenRouterFundsRepository, error) {
	status, _, err := s.OpenRouterKeySettings.Save(ctx, kind, value)
	return status, s.reading, err
}

func openRouterConfigFixture(t *testing.T) (*model, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENROUTER_API_KEY", "fixture-env-key")
	var keys ports.OpenRouterKeySettings
	var reader ports.OpenRouterFundsRepository
	if err := fx.New(fx.NopLogger, openrouter.Module, fx.Populate(&keys, &reader)).Err(); err != nil {
		t.Fatal(err)
	}
	m := configModel(t)
	m.settings.openRouterKeys = keys
	m.quota.fundsReader = reader
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 20})
	enterCommand(m, "config")
	return m, filepath.Join(home, ".config", "yapnesia", "openrouter.key")
}

func assertKeySettingsView(t *testing.T, m *model, present, absent string) {
	t.Helper()
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, absent) {
		t.Fatal("unexpected content in OpenRouter settings view")
	}
	if !strings.Contains(view, present) {
		t.Fatalf("OpenRouter settings view is missing %q", present)
	}
}
