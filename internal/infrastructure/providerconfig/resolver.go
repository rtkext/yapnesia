package providerconfig

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"yapnesia/internal/domain/entity"
)

type Resolver struct{}

type Resolved struct {
	Binary, BinaryError, SessionsPath, HistoryError   string
	DatabasePath, LegacyPath, DataHome                string
	OverrideBinary, OverrideSessions, InvalidSessions bool
}

// Executable never permits autodetection to replace a malformed manual override.
func (r Resolved) Executable(fallback string) string {
	switch {
	case r.Binary != "":
		return r.Binary
	case r.OverrideBinary:
		return os.DevNull
	default:
		return fallback
	}
}

// HistoryPath prevents malformed paths from being interpreted as the working directory.
func (r Resolved) HistoryPath() string {
	if r.InvalidSessions {
		return os.DevNull
	}
	return r.SessionsPath
}

// Runtime is the path-only startup snapshot shared by provider adapters.
type Runtime struct {
	providers map[entity.SessionSource]Resolved
}

func NewRuntime(start entity.ProviderStartupSettings) Runtime {
	r := Runtime{providers: make(map[entity.SessionSource]Resolved)}
	for source := range candidates {
		if start.Err != nil {
			// An unreadable config may name a different store. Native actions must not fall back.
			r.providers[source] = Resolved{InvalidSessions: true, OverrideBinary: true}
			continue
		}
		r.providers[source] = resolve(source, start.Paths[source])
	}
	return r
}

func (r Runtime) For(source entity.SessionSource) Resolved { return r.providers[source] }

func (Resolver) Inspect(ctx context.Context, source entity.SessionSource, paths entity.ProviderPaths) entity.ProviderInstallation {
	resolved := resolve(source, paths)
	result := entity.ProviderInstallation{
		Binary: resolved.Binary, BinaryError: resolved.BinaryError,
		SessionsPath: resolved.SessionsPath, HistoryError: resolved.HistoryError,
	}
	if resolved.Binary != "" && resolved.BinaryError == "" {
		result.Version = ProbeVersion(ctx, resolved.Binary, "", nil)
	}
	return result
}

// The default roots belong to the providers; session discovery stays in their adapters.
var candidates = map[entity.SessionSource]struct{ cli, root, env string }{
	entity.SessionSourceCodex:          {"codex", ".codex", "CODEX_HOME"},
	entity.SessionSourceKimi:           {"kimi", ".kimi-code", "KIMI_CODE_HOME"},
	entity.SessionSourceOpenCode:       {cli: "opencode"},
	entity.SessionSourceAntigravity:    {root: ".gemini/antigravity"},
	entity.SessionSourceAntigravityCLI: {"agy", ".gemini/antigravity-cli", ""},
}

func resolve(source entity.SessionSource, paths entity.ProviderPaths) Resolved {
	candidate, known := candidates[source]
	if !known {
		return Resolved{}
	}
	home, homeErr := os.UserHomeDir()
	var r Resolved
	if candidate.cli != "" {
		r.OverrideBinary = strings.TrimSpace(paths.Binary) != ""
		if r.OverrideBinary {
			var err error
			r.Binary, err = manualPath(paths.Binary, home, homeErr)
			if err == nil {
				err = executableError(r.Binary)
			}
			switch {
			case errors.Is(err, fs.ErrNotExist):
				r.BinaryError = "Binary path not found"
			case err != nil:
				r.BinaryError = "Invalid binary path: " + err.Error()
			}
		} else {
			r.Binary = findBinary(candidate.cli, home)
			if r.Binary == "" {
				r.BinaryError = "CLI not found"
			}
		}
	}

	r.OverrideSessions = strings.TrimSpace(paths.SessionsPath) != ""
	var err error
	switch {
	case r.OverrideSessions:
		r.SessionsPath, err = manualPath(paths.SessionsPath, home, homeErr)
		if err == nil && source == entity.SessionSourceOpenCode {
			err = r.resolveOpenCodeManual()
		}
	case source == entity.SessionSourceOpenCode:
		err = r.resolveOpenCodeDefault(home, homeErr)
	default:
		r.SessionsPath = strings.TrimSpace(os.Getenv(candidate.env))
		if r.SessionsPath == "" {
			r.SessionsPath, err = homePath(home, homeErr, candidate.root)
		} else {
			r.SessionsPath, err = filepath.Abs(r.SessionsPath)
		}
	}
	if err != nil {
		if r.SessionsPath == "" {
			r.SessionsPath = strings.TrimSpace(paths.SessionsPath)
		}
		r.InvalidSessions = true
		r.HistoryError = "Invalid history path: " + err.Error()
		return r
	}
	if source == entity.SessionSourceOpenCode {
		r.HistoryError = r.openCodeHistoryStatus()
	} else {
		r.HistoryError = historyError(checkPath(r.SessionsPath, true))
	}
	return r
}

func manualPath(path, home string, homeErr error) (string, error) {
	path = strings.TrimSpace(path)
	switch {
	case strings.ContainsFunc(path, unicode.IsControl):
		return "", errors.New("path contains control characters")
	case filepath.IsAbs(path):
		return filepath.Clean(path), nil
	case strings.HasPrefix(path, "~/"):
		return homePath(home, homeErr, path[2:])
	default:
		return "", errors.New("use an absolute path or ~/…")
	}
}

func homePath(home string, homeErr error, suffix string) (string, error) {
	if homeErr != nil {
		return "", homeErr
	}
	return filepath.Abs(filepath.Join(home, filepath.FromSlash(suffix)))
}

func findBinary(name, home string) string {
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) && checkPath(path, false) == nil {
		return path
	}
	var dirs []string
	if filepath.IsAbs(home) {
		for _, sub := range []string{".local/bin", ".opencode/bin", ".bun/bin", ".npm-global/bin", "bin"} {
			dirs = append(dirs, filepath.Join(home, filepath.FromSlash(sub)))
		}
		if name == "kimi" {
			dirs = append(dirs, filepath.Join(home, ".kimi-code", "bin"))
		}
	}
	for _, dir := range append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/home/linuxbrew/.linuxbrew/bin") {
		path := filepath.Join(dir, name)
		if executableError(path) == nil {
			return path
		}
	}
	return ""
}

func executableError(path string) error {
	if err := checkPath(path, false); err != nil {
		return err
	}
	if _, err := exec.LookPath(path); err != nil {
		return errors.New("file is not executable")
	}
	return nil
}

func checkPath(path string, directory bool) error {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return err
	case directory && !info.IsDir():
		return errors.New("expected a directory")
	case !directory && !info.Mode().IsRegular():
		return errors.New("expected a regular file")
	default:
		return nil
	}
}

func historyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fs.ErrNotExist):
		return "History path not found"
	default:
		return "Invalid history path: " + err.Error()
	}
}

func (r *Resolved) resolveOpenCodeDefault(home string, homeErr error) error {
	db := os.Getenv("OPENCODE_DB")
	if db == ":memory:" || filepath.IsAbs(db) {
		r.SessionsPath, r.DatabasePath = db, db
		return nil
	}
	dataHome, err := homePath(home, homeErr, ".local/share")
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		dataHome, err = filepath.Abs(xdg)
	}
	if err != nil {
		return err
	}
	r.DataHome = dataHome
	r.SessionsPath = filepath.Join(dataHome, "opencode")
	if db != "" {
		r.DatabasePath = filepath.Join(r.SessionsPath, db)
		r.SessionsPath = r.DatabasePath
	} else {
		r.DatabasePath = filepath.Join(r.SessionsPath, "opencode.db")
		r.LegacyPath = filepath.Join(r.SessionsPath, "storage")
	}
	return nil
}

func (r *Resolved) resolveOpenCodeManual() error {
	info, err := os.Stat(r.SessionsPath)
	switch {
	case err == nil && info.Mode().IsRegular():
		r.DatabasePath = r.SessionsPath
		return nil
	case err == nil && !info.IsDir():
		return errors.New("expected a data directory or a SQLite file")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	case errors.Is(err, fs.ErrNotExist):
		// shortcut: a missing path without a SQLite suffix is a directory until restart or inspection can see its type.
		switch strings.ToLower(filepath.Ext(r.SessionsPath)) {
		case ".db", ".sqlite", ".sqlite3":
			r.DatabasePath = r.SessionsPath
			return nil
		}
	}
	r.DatabasePath = filepath.Join(r.SessionsPath, "opencode.db")
	r.LegacyPath = filepath.Join(r.SessionsPath, "storage")
	if filepath.Base(r.SessionsPath) == "opencode" {
		r.DataHome = filepath.Dir(r.SessionsPath)
	}
	return nil
}

func (r Resolved) openCodeHistoryStatus() string {
	if r.DatabasePath == ":memory:" {
		return ""
	}
	err := checkPath(r.DatabasePath, false)
	if r.LegacyPath != "" && errors.Is(err, fs.ErrNotExist) {
		err = checkPath(filepath.Join(r.LegacyPath, "session"), true)
	}
	return historyError(err)
}

const outputLimit = 4096

type probeOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (o *probeOutput) Write(p []byte) (int, error) {
	n := min(len(p), outputLimit-o.buffer.Len())
	_, _ = o.buffer.Write(p[:n])
	o.overflow = o.overflow || n < len(p)
	return len(p), nil
}

// ProbeVersion performs a bounded version check with the same dir and environment as the caller's command.
func ProbeVersion(parent context.Context, binary, dir string, env []string) string {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--version")
	cmd.Dir, cmd.Env = dir, env
	// A child may leave inherited output pipes open after the CLI exits.
	cmd.WaitDelay = 100 * time.Millisecond
	var stdout, stderr probeOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stdout.overflow || stderr.overflow {
		return ""
	}
	for _, output := range []string{stdout.buffer.String(), stderr.buffer.String()} {
		version, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
		if version = strings.TrimSpace(version); version != "" && !strings.ContainsFunc(version, unicode.IsControl) {
			return version
		}
	}
	return ""
}
