package providerconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yapnesia/internal/domain/entity"
)

func TestUnreadableStartupSettingsDoNotSelectAnotherStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fallback := filepath.Join(home, ".codex")
	if err := os.Mkdir(fallback, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", fallback)
	resolved := NewRuntime(entity.ProviderStartupSettings{Err: errors.New("malformed provider configuration")}).For(entity.SessionSourceCodex)
	if resolved.HistoryPath() == fallback || !resolved.InvalidSessions || resolved.Executable("codex") != os.DevNull {
		t.Fatalf("failed config must not permit reading or acting on a different profile: %+v", resolved)
	}
}

func TestStartupResolvesBinaryWithoutRunningIt(t *testing.T) {
	home := t.TempDir()
	pathDir := filepath.Join(home, "path")
	t.Setenv("HOME", home)
	t.Setenv("PATH", pathDir)
	t.Setenv("CODEX_HOME", "")
	marker := filepath.Join(home, "launched")
	t.Setenv("PROBE_MARKER", marker)
	content := "#!/bin/sh\n[ \"$1\" = --version ] || exit 1\n: > \"$PROBE_MARKER\"\nprintf 'codex-cli 1.2.3\\n'\n"
	pathBinary := executable(t, pathDir, "codex", content)
	fallback := executable(t, filepath.Join(home, ".local", "bin"), "codex", content)
	settings := entity.ProviderStartupSettings{}

	runtime := NewRuntime(settings)
	resolved := runtime.For(entity.SessionSourceCodex)
	if resolved.Binary != pathBinary || resolved.SessionsPath != filepath.Join(home, ".codex") {
		t.Fatalf("unexpected startup paths: %+v", resolved)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("startup ran provider executable (stat error %v)", err)
	}

	t.Setenv("PATH", t.TempDir())
	if got := NewRuntime(settings).For(entity.SessionSourceCodex); got.Binary != fallback {
		t.Fatalf("did not find home-local CLI: %+v", got)
	}
	if got := runtime.For(entity.SessionSourceCodex); got.Binary != pathBinary {
		t.Fatalf("startup path changed after PATH update: %+v", got)
	}
	got := (Resolver{}).Inspect(context.Background(), entity.SessionSourceCodex, entity.ProviderPaths{})
	if got.Binary != fallback || got.Version != "codex-cli 1.2.3" || got.BinaryError != "" {
		t.Fatalf("unexpected detected version: %+v", got)
	}
}

func TestKimiIsFoundInItsInstallerDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	binary := executable(t, filepath.Join(home, ".kimi-code", "bin"), "kimi", "#!/bin/sh\nexit 1\n")
	if got := NewRuntime(entity.ProviderStartupSettings{}).For(entity.SessionSourceKimi); got.Binary != binary || got.BinaryError != "" {
		t.Fatalf("did not find the Kimi installation: %+v", got)
	}
}

func TestManualPathsNeverFallBackToAuto(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("CODEX_HOME", home)
	executable(t, home, "codex", "#!/bin/sh\nprintf 'unexpected\\n'\n")
	for _, tc := range []struct {
		name, binary, sessions string
		resolvedBinary         string
		invalidSessions        bool
	}{
		{"missing", "~/missing-cli", "~/missing-history", filepath.Join(home, "missing-cli"), false},
		{"relative", "codex", ".", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := entity.SessionSourceCodex
			paths := entity.ProviderPaths{Binary: tc.binary, SessionsPath: tc.sessions}
			got := NewRuntime(entity.ProviderStartupSettings{Paths: entity.ProviderSettings{source: paths}}).For(source)
			if tc.invalidSessions && (got.Executable("codex") != os.DevNull || got.HistoryPath() != os.DevNull) {
				t.Fatalf("malformed overrides could fall back to another executable or store: %+v", got)
			}
			if got.Binary != tc.resolvedBinary || !got.OverrideBinary || !got.OverrideSessions ||
				got.BinaryError == "" || got.HistoryError == "" || got.InvalidSessions != tc.invalidSessions ||
				!tc.invalidSessions && got.SessionsPath != filepath.Join(home, "missing-history") {
				t.Fatalf("manual overrides were not honored: %+v", got)
			}
			if tc.name == "missing" && !strings.Contains(got.BinaryError, "not found") {
				t.Fatalf("missing binary was not reported as missing: %+v", got)
			}
			if inspected := (Resolver{}).Inspect(context.Background(), source, paths); inspected.Version != "" {
				t.Fatalf("inspected another CLI instead of reporting invalid override: %+v", inspected)
			}
		})
	}
}

func TestDesktopIgnoresBinaryOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	binary := executable(t, home, "probe", "#!/bin/sh\nprintf 'unexpected\\n'\n")
	got := (Resolver{}).Inspect(context.Background(), entity.SessionSourceAntigravity, entity.ProviderPaths{Binary: binary, SessionsPath: home})
	if got.Binary != "" || got.BinaryError != "" || got.Version != "" || got.SessionsPath != home || got.HistoryError != "" {
		t.Fatalf("desktop provider must inspect only its history root: %+v", got)
	}
}

func TestHistoryDefaultsPreserveProviderEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex-profile"))
	t.Setenv("KIMI_CODE_HOME", filepath.Join(home, "kimi-profile"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OPENCODE_DB", "")
	for source, path := range map[entity.SessionSource]string{
		entity.SessionSourceCodex:          filepath.Join(home, "codex-profile"),
		entity.SessionSourceKimi:           filepath.Join(home, "kimi-profile"),
		entity.SessionSourceOpenCode:       filepath.Join(home, ".local", "share", "opencode"),
		entity.SessionSourceAntigravity:    filepath.Join(home, ".gemini", "antigravity"),
		entity.SessionSourceAntigravityCLI: filepath.Join(home, ".gemini", "antigravity-cli"),
	} {
		t.Run(string(source), func(t *testing.T) {
			got := NewRuntime(entity.ProviderStartupSettings{}).For(source)
			if got.SessionsPath != path || got.HistoryError == "" || got.InvalidSessions {
				t.Fatalf("unexpected history default: %+v", got)
			}
		})
	}
}

func TestOpenCodeSelectsOnlyTheConfiguredStore(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("PATH", base)
	t.Setenv("XDG_DATA_HOME", base)
	dir := filepath.Join(base, "opencode")
	storage := filepath.Join(dir, "storage")
	if err := os.MkdirAll(filepath.Join(storage, "session"), 0700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "custom")
	if err := os.WriteFile(db, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s := entity.SessionSourceOpenCode
	for _, tc := range []struct {
		name, env, manual, database, legacy, dataHome string
	}{
		{"legacy default", "", "", filepath.Join(dir, "opencode.db"), storage, base},
		{"relative database override", "custom", "", db, "", base},
		{"memory override", ":memory:", "", ":memory:", "", ""},
		{"manual database", "/other.db", db, db, "", ""},
		{"manual native directory", "/other.db", dir, filepath.Join(dir, "opencode.db"), storage, base},
		{"manual non-native directory", "/other.db", base, filepath.Join(base, "opencode.db"), filepath.Join(base, "storage"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENCODE_DB", tc.env)
			got := NewRuntime(entity.ProviderStartupSettings{Paths: entity.ProviderSettings{s: {SessionsPath: tc.manual}}}).For(s)
			if got.DatabasePath != tc.database || got.LegacyPath != tc.legacy || got.DataHome != tc.dataHome || got.InvalidSessions {
				t.Fatalf("OpenCode selected wrong store: %+v", got)
			}
			if tc.name != "manual non-native directory" && got.HistoryError != "" {
				t.Fatalf("available OpenCode store not detected: %+v", got)
			}
		})
	}
}

func TestVersionProbeFailureLeavesExecutableDetected(t *testing.T) {
	for _, tc := range []struct {
		name, script  string
		cancelQuickly bool
	}{
		{"nonzero exit", "exit 1", false},
		{"context cancellation", "exec /bin/sleep 8", true},
		{"oversized version", "i=0; while [ \"$i\" -lt 4096 ]; do printf '0123456789'; i=$((i + 1)); done", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := executable(t, dir, "codex", "#!/bin/sh\n"+tc.script+"\n")
			ctx := context.Background()
			if tc.cancelQuickly {
				deadline, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				ctx = deadline
			}
			start := time.Now()
			got := (Resolver{}).Inspect(ctx, entity.SessionSourceCodex, entity.ProviderPaths{Binary: binary, SessionsPath: dir})
			if got.Binary != binary || got.BinaryError != "" || strings.TrimSpace(got.Version) != "" {
				t.Fatalf("expected detected CLI with no version: binary %q; error %q; version length %d", got.Binary, got.BinaryError, len(got.Version))
			}
			if tc.cancelQuickly && time.Since(start) > time.Second {
				t.Fatalf("version probe ignored cancellation: %s", time.Since(start))
			}
		})
	}
}

func executable(t *testing.T, dir, name, contents string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(contents), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}
