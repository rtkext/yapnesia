# OpenRouter API Key Configuration Implementation Plan

> **For agentic workers:** Use `superpowers:executing-plans` or `superpowers:subagent-driven-development`. Check off steps on completion.

**Goal:** Configure the OpenRouter key budget from the existing `:config` screen, without exporting a key in the shell.

**Architecture:** The OpenRouter Fx module provides its existing budget reader plus a settings port. Both use the same startup key resolution; the TUI receives only a status and a write operation, never the saved key itself.

**Tech stack:** Go, Fx, Bubble Tea text input, the existing OpenRouter HTTP client.

**Spec:** [OpenRouter API key in :config](../specs/2026-12-04-openrouter-key-config-design.md).

## Constraints

- Save to `~/.config/ass/openrouter.key` with mode `0600`; do not store the secret in TOML, logs, or diagnostics.
- A saved key takes precedence. Only a missing saved key falls back to `OPENROUTER_API_KEY`.
- TUI and daemon use a startup snapshot. No new dependencies, polling, endpoint, or account-wallet display.
- Use the existing worktree. No real credentials or network in the tests; no branches or commits.

## Review focus

- A symlink, public file, or malformed token must not silently select the environment key.
- Removing the saved key takes effect only at the next startup; unreadable storage must not block startup.
- The edit buffer must not appear in the TUI or persist after pressing Esc or successfully saving.
- A failed save must not report success, clear the existing key, or launch a quota request.

### Task 1: Private storage and startup resolution

**Files:** `internal/application/ports/openrouter_key_settings.go`, `internal/infrastructure/openrouter/{key_settings,key_settings_test,module}.go`.

- [x] Write an Fx test `TestKeySettingsResolveAtStartup`. Use `t.TempDir()`, a synthetic environment key, and the budget reader's existing fake HTTP transport pattern. Assert the authorization header uses the saved key when both sources are set, that an existing reader retains its key after Save, and that a fresh reader uses the environment key after a blank save. Check the newly written key file's mode is `0600`.
- [x] Write `TestKeySettingsRejectUnsafeSavedKey` for a symlink, public permissions, and a token containing whitespace or controls. Assert the settings port returns a redacted error and the budget reader sends no request or fallback. Assert an invalid replacement leaves a prior valid key unmodified. Run the package tests to see these fail without the new behavior.
- [x] Add `ports.OpenRouterKeySettings`: `Status(context.Context) (OpenRouterKeyStatus, error)` and `Save(context.Context, string) (OpenRouterKeyStatus, error)`. Status contains a source (unset, environment, or saved) and `RestartRequired bool`, never the key. A status read failure is reported separately.
- [x] In `key_settings.go` resolve the path relative to the user home. Read only a regular owner-private file (no symlinks); bound reads to 4096 bytes. Normalize surrounding whitespace, validate the token before using or replacing it, and reject embedded whitespace/control characters with an error that does not contain the input. Save through a same-directory `0600` temporary file and atomic rename, preserving the previous key on error. Blank saves remove only the designated file; an absent file is success.
- [x] In `module.go`, provide both ports from one Fx constructor with a shared startup lookup. Keep only a digest for comparing the current effective key with the startup key in the settings implementation. Construct the existing budget reader with that startup key, or leave it unconfigured if resolution fails. Restart status follows effective key changes, not merely a different source with the same key.
- [x] Run `GOPROXY=off go test -mod=readonly -race ./internal/infrastructure/openrouter ./internal/entrypoint/cli`.

### Task 2: Masked configuration editor

**Files:** `internal/entrypoint/cli/handlers.go`, `internal/entrypoint/tui/{sessions,settings,settings_editor,openrouter_settings_test}.go`, `README.md`.

- [x] Write `TestOpenRouterKeyEditorMasksAndSaves` with a synthetic secret and real Bubble Tea key/paste messages. Assert the screen never contains the value; Esc leaves storage alone; a successful save clears the editor and shows the new source plus `restart required`; a blank save shows the environment source when available. Write `TestOpenRouterKeyEditorReportsSaveFailure` for a redacted error and unchanged status. Run the focused TUI tests and verify failure before wiring.
- [x] Populate the settings port in `browseSessions` and pass it in `tui.RunOptions`. Register the **OpenRouter → API key** row independently of history providers. Refresh its status when opening settings. Use `textinput.EchoPassword`, no prefilled secret, and reset the input on cancel or successful save. Show **Blank = remove saved key** in the editor and reuse the existing **restart required** indicator. Show a short, redacted failure without changing the displayed source on a failed save.
- [x] Update the README's OpenRouter quota paragraph with the editor, file path and unencrypted storage, precedence, restart, and fallback. Keep the distinction between key budget and account balance.
- [x] Run `GOPROXY=off go build -mod=readonly ./...`, `GOPROXY=off go vet -mod=readonly ./...`, `GOPROXY=off go test -mod=readonly -race ./...`, and `git diff --check`.
