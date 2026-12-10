# TUI session resume implementation plan

> Execute inline with superpowers:executing-plans.

**Goal:** Add the `:resume` and list Enter picker with **Resume CLI** and **Copy resume**.

**Spec:** [Session resume](../specs/2026-12-03-tui-resume-design.md)

**Architecture:** `ports.Cmd` adapters return provider-native executable and arguments, and the use case attaches the recorded working directory and builds the quoted clipboard text. The CLI entrypoint prepares the child process; the TUI returns its launch function only after closing.

## 1. Command contract and providers

- [x] Test Fx-backed `ResumeUseCase.Execute(session)` with Codex, Kimi Code, OpenCode, subagents for all providers, unsupported provider, and invalid ID/directory. Test POSIX quoting with spaces, apostrophes, and shell metacharacters.
- [x] Add `entity.ResumeCommand`, `ports.Cmd.ResumeCommand(id)`, `usecases.ResumeUseCase`, and the three provider methods in `internal/infrastructure/{codex,kimi,opencode}/resume.go`. Register them under `session_repositories` with Fx.
- [x] Confirm RED then GREEN for command construction and provider wiring.

## 2. Modal and terminal handoff

- [x] Test list Enter, `:resume`, clipboard, Esc, retry after failed preflight, and losing the selected session while the modal is open. Preserve preview Enter behavior.
- [x] Use `pkg/tui.RenderPopup` in `internal/entrypoint/tui/resume.go`; connect command and key handling. Return the prepared child launch from `tui.Run`. In `internal/entrypoint/cli/resume.go`, prepare the executable and directory with inherited standard streams and no shell.
- [x] Test a fake executable under a pseudo-terminal: the TUI exits before the child starts, and the child receives the selected directory, exact arguments, and working terminal.
- [x] Document provider registration in `AGENTS.md` and hotkeys in README. Run `go test -mod=readonly -race ./...`, `go build -mod=readonly ./...`, and `git diff --check`.

## Review focus

- Use the selected provider's exact session ID, never a parent substitute.
- Preserve shell metacharacters as literal data when copying and launching.
- An invalid executable or directory must not quit the browser.
- A session removed during background refresh must not launch from a stale modal.
- Return the user to the shell after the child exits, not back to the browser.

Verified the handoff in a pseudo-terminal for all three providers with fake executables; no real user session was resumed.

The final terminal check also verified absolute storage overrides and OpenCode standalone mode for a custom database.
