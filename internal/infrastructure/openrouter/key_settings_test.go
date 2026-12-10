package openrouter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	"go.uber.org/fx"
)

func TestKeySettingsResolveAtStartup(t *testing.T) {
	path := keyFixturePath(t)
	t.Setenv("OPENROUTER_API_KEY", "fixture-env-key")
	var keys ports.OpenRouterKeySettings
	original := fixtureFunds(t, &keys)
	assertFundsKey(t, original, entity.OpenRouterAPIKey, "fixture-env-key")

	for _, step := range []struct {
		value, effective string
		source           ports.OpenRouterKeySource
		editKind, kind   entity.OpenRouterKeyKind
	}{
		{"  fixture-local-key  ", "fixture-local-key", ports.OpenRouterKeySaved, entity.OpenRouterAPIKey, entity.OpenRouterAPIKey},
		{"fixture-management", "fixture-management", ports.OpenRouterKeySaved, entity.OpenRouterManagementKey, entity.OpenRouterManagementKey},
		{"", "fixture-env-key", ports.OpenRouterKeyEnvironment, entity.OpenRouterManagementKey, entity.OpenRouterAPIKey},
	} {
		status, updated, err := keys.Save(t.Context(), step.editKind, step.value)
		if err != nil || status.Source != step.source || status.Kind != step.kind {
			t.Fatalf("Save status=%+v err=%v; want source=%v kind=%v", status, err, step.source, step.kind)
		}
		if step.value != "" {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("saved key must use permissions 0600: %v, %v", info, err)
			}
		} else if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("removing a saved key should remove its file: %v", err)
		}
		assertFundsKey(t, original, entity.OpenRouterAPIKey, "fixture-env-key")
		assertFundsKey(t, updated.(*fundsRepository), step.kind, step.effective)
		assertFundsKey(t, fixtureFunds(t), step.kind, step.effective)
	}
}

func TestKeySettingsRejectUnsafeSavedKey(t *testing.T) {
	for _, kind := range []string{"symlink", "dangling symlink", "public", "invalid", "empty", "oversized", "unknown type", "truncated type", "extra line"} {
		t.Run(kind, func(t *testing.T) {
			path := keyFixturePath(t)
			t.Setenv("OPENROUTER_API_KEY", "fixture-env-key")
			const fixture = "fixture-secret"
			switch kind {
			case "symlink", "dangling symlink":
				target := filepath.Join(filepath.Dir(path), "other")
				if kind == "symlink" {
					writeKeyFixture(t, target, fixture, 0o600)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "public":
				writeKeyFixture(t, path, fixture, 0o644)
			case "invalid":
				writeKeyFixture(t, path, fixture+"\nheader", 0o600)
			case "empty":
				writeKeyFixture(t, path, "", 0o600)
			case "oversized":
				writeKeyFixture(t, path, strings.Repeat(fixture, 512), 0o600)
			case "unknown type":
				writeKeyFixture(t, path, "type: unknown\n"+fixture, 0o600)
			case "truncated type":
				writeKeyFixture(t, path, "type: management\n", 0o600)
			case "extra line":
				writeKeyFixture(t, path, "type: management\n"+fixture+"\nextra", 0o600)
			}
			var settings ports.OpenRouterKeySettings
			reader := fixtureFunds(t, &settings)
			if _, err := settings.Status(t.Context()); err == nil || strings.Contains(err.Error(), fixture) {
				t.Fatalf("expected a redacted status error, got %v", err)
			}
			reader.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("an unsafe saved key must not yield a request, even with an environment key")
				return nil, nil
			})
			if _, err := reader.Read(t.Context()); err == nil {
				t.Fatal("an unsafe saved key must disable the budget reader")
			}
		})
	}
}

func TestKeySettingsRejectedReplacementPreservesLegacyKey(t *testing.T) {
	path := keyFixturePath(t)
	t.Setenv("OPENROUTER_API_KEY", "")
	writeKeyFixture(t, path, "fixture-old-key", 0o600)
	var settings ports.OpenRouterKeySettings
	initial := fixtureFunds(t, &settings)
	assertFundsKey(t, initial, entity.OpenRouterAPIKey, "fixture-old-key")
	const invalid = "fixture-replacement"
	if _, _, err := settings.Save(t.Context(), entity.OpenRouterManagementKey, invalid+"\tmore"); err == nil || strings.Contains(err.Error(), invalid) {
		t.Fatalf("invalid replacement must return a redacted error, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := settings.Save(ctx, entity.OpenRouterManagementKey, "fixture-new"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save must fail: %v", err)
	}
	assertFundsKey(t, fixtureFunds(t), entity.OpenRouterAPIKey, "fixture-old-key")
}

func writeKeyFixture(t *testing.T, path, body string, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func keyFixturePath(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "yapnesia")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "openrouter.key")
}

func fixtureFunds(t *testing.T, targets ...any) *fundsRepository {
	t.Helper()
	var reader ports.OpenRouterFundsRepository
	app := fx.New(fx.NopLogger, Module, fx.Populate(append(targets, &reader)...))
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	return reader.(*fundsRepository)
}

func assertFundsKey(t *testing.T, reader *fundsRepository, kind entity.OpenRouterKeyKind, want string) {
	t.Helper()
	url, response := "https://openrouter.ai/api/v1/key", `{"data":{"limit":20,"limit_remaining":5}}`
	if kind == entity.OpenRouterManagementKey {
		url, response = "https://openrouter.ai/api/v1/credits", `{"data":{"total_credits":15,"total_usage":10}}`
	}
	sentExpectedKey := false
	reader.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		sentExpectedKey = req.URL.String() == url && req.Header.Get("Authorization") == "Bearer "+want
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	budget, err := reader.Read(t.Context())
	if err != nil || reader.Kind() != kind || budget.RemainingUSD == nil || *budget.RemainingUSD != 5 || !sentExpectedKey {
		t.Fatalf("funds=%+v err=%v: request must use the expected key and endpoint", budget, err)
	}
}
