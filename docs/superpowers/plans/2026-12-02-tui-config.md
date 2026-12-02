# TUI column settings implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the `:config` command and a fullscreen editor for the ordered session columns.

**Architecture:** A settings use case validates the column IDs and uses a repository port. The filesystem adapter reads and atomically saves TOML; the Bubble Tea entrypoint owns the draft and layout.

**Tech Stack:** Go, Fx, Bubble Tea/Bubbles v2, BurntSushi/toml (already in go.mod).

**Spec:** `docs/superpowers/specs/2026-12-02-tui-config-design.md`

## Global constraints

- Use `$HOME/.config/ass/config.toml` and `[table].columns`; do not create a file on read.
- Preserve existing reusable widgets and keep app-specific state out of `pkg/tui`.
- Continue in the shared checkout: the current session catalog and TUI depend on uncommitted changes. Do not stage other work.

## Review focus

- Missing config produces defaults; invalid columns never reach the repository (task 1).
- An existing malformed or unsupported document survives an attempted save unchanged (task 2).
- Closing settings discards its draft; saving an invalid draft keeps the page open (task 3).
- A valid save reorders headers and values without a restart; the saved order loads in a fresh model (task 3).
- Narrow panes retain the existing compact mode without switching back to the default column order (task 3).

### Task 1: Settings use case

Files: `internal/application/ports/settings_repository.go`, `internal/application/usecases/settings.go`, `internal/application/usecases/settings_test.go`, `internal/application/usecases/module.go`.

- [x] Test absent config defaults and table-drive rejection of `[]`, `["agent", "agent"]`, and `["unknown"]` without a write. Run `go test ./internal/application/usecases -run TestSettings` for RED.
- [x] Implement `SettingsRepository.Load(context.Context) ([]string, error)` and `Save(context.Context, []string) error`; absent file is `fs.ErrNotExist`. Provide `NewSettingsUseCase(ports.SettingsRepository) SettingsUseCase` with the same method signatures. Return defaults with the error on a failed load other than absent config. Register through Fx.
- [x] Run `go test ./internal/application/...` for GREEN.

### Task 2: TOML adapter

Files: `internal/infrastructure/settings/repository.go`, `internal/infrastructure/settings/repository_test.go`, `internal/infrastructure/module.go`, `go.mod`.

- [x] In a temporary `HOME`, test round-trip of `["project", "agent"]` at the agreed TOML location, and assert malformed or unsupported documents stay unchanged after Save. Run `go test ./internal/infrastructure/settings` for RED.
- [x] Implement `settings.Repository` against the port using only declared TOML keys. Encode to a temp file in the same directory and rename after a successful flush and close. Supply the adapter through Fx; promote the existing TOML dependency to direct.
- [x] Run `go test ./internal/infrastructure/settings` for GREEN.

### Task 3: Command mode and layout

Files: `internal/entrypoint/tui/settings.go`, `internal/entrypoint/tui/sessions.go`, `internal/entrypoint/tui/settings_test.go`, `internal/entrypoint/tui/sessions_test.go`, `internal/entrypoint/cli/handlers.go`, `README.md`.

- [x] Drive `:config` in the session model with a temporary HOME. Assert invalid/unsaved drafts do not alter the previous screen/file, while a successful save shows `PROJECT` before `AGENT`, omits `SESSION`, and survives reopening; include the compact layout. Run `go test ./internal/entrypoint/tui -run TestConfig` for RED.
- [x] Supply `usecases.SettingsUseCase` to `Run` from Fx. Use Bubbles textinput for the Ex prompt and array draft; capture input and mouse events while modal. Render from configured column IDs in both headers and rows, keep focus on return, and report errors in the editor. Document keys and config in the README.
- [x] Run `go test ./...`, `go build ./...`, and a temporary-HOME terminal smoke test for GREEN. Leave concurrent files and staged changes untouched.

## Verification

- Review found two edge cases. A semantically invalid existing file now blocks a save, and errors stay visible at terminal height three. Both were reproduced before the fix.
- `go test ./... -count=1` (65 tests) and `go build ./...` passed. A PTY smoke test with a temporary home exercised real key input, a rejected draft, TOML save, live layout, and clean exit.
- Application changes remain unstaged in the shared checkout.
