# OpenRouter Account Balance Implementation Plan

> **For agentic workers:** Use `superpowers:executing-plans` to implement this inline. Steps use checkboxes.

**Goal:** Select the OpenRouter credential type in `:config` and show either key budget or account balance in `:quota` and the expanded macOS overview.

**Architecture:** Keep typed billing funds outside quota windows. The adapter binds an immutable reader to the explicitly selected credential; settings return a fresh reader on save for TUI, while the daemon uses Fx startup composition.

**Tech stack:** Go, Fx, the existing OpenRouter HTTP client, Bubble Tea text input.

**Spec:** [OpenRouter account balance](../specs/2026-12-04-openrouter-account-balance-design.md).

## Constraints

- Stay in the current worktree. No subagents, commits, or live API credentials in verification.
- Reuse the private, unencrypted `openrouter.key` file with mode `0600`. Preserve the legacy untyped file and ordinary environment fallback.
- Use only the selected fixed read-only endpoint, with bounded responses, no redirects and existing 429 backoff. Do not add network requests in the editor or alter compact badges or Alt mode.

## Review focus

- Invalid or missing credits fields must not produce a fake zero or fall back to the ordinary endpoint.
- An unknown file type must not send a typed credential to `/api/v1/key`.
- Failed writes, cancel and an empty edit must follow distinct paths.
- A delayed response from an earlier key must not display after switching keys or changing mode.
- TUI applies a local edit immediately; daemon only changes after restart.

### Task 1: Type the adapter and local credentials

**Files:** `internal/domain/entity/key_budget.go`, `internal/application/ports/{key_budget_repository,openrouter_key_settings}.go`, `internal/infrastructure/openrouter/{budget,key_settings,module,budget_test,key_settings_test}.go`.

- [x] Add failing fixture tests for management transport. Assert `GET https://openrouter.ai/api/v1/credits` with the correct synthetic bearer; feed totals `100.5` and `25.75` and expect `74.75`, plus zero, negative, missing/null totals, 403 and redirect. On errors verify no second endpoint is tried.
- [x] Introduce `entity.OpenRouterKeyKind` (unset, API, management), `entity.OpenRouterFunds` (remaining USD, optional key reset) and `ports.OpenRouterFundsRepository` (`Kind() entity.OpenRouterKeyKind`, `Read(context.Context) (entity.OpenRouterFunds, error)`); keep the ordinary contract until Task 2 switches callers. The selected kind chooses parser and fixed URL on the existing HTTP path. A funds reader with no configured key reports unset.
- [x] Add failing storage tests for plain legacy keys, typed round-trip with mode `0600`, corruption/unknown type, cancel-safe writes, invalid replacement preserving old data, and blank removal restoring the ordinary environment key. Keep the existing symlink and permissions cases.
- [x] Keep ordinary disk content a single token line. Store management with `type: management` on the first line and the token on the next line, written in one atomic replacement. The space in the marker prevents a truncated typed file from being read as an ordinary token. Reject unknown or extra lines. Settings report the type and source but not the token. Change Save to `Save(context.Context, entity.OpenRouterKeyKind, string) (ports.OpenRouterKeyStatus, ports.OpenRouterFundsRepository, error)`; migrate its TUI call in Task 2. Have Fx provide the typed startup reader.
- [x] Verify transport and storage with `GOPROXY=off go test -mod=readonly -race ./internal/infrastructure/openrouter`.

### Task 2: Integrate both displays and apply TUI edits

**Files:** `internal/entrypoint/{cli/handlers.go,cli/daemon_darwin.go,menubar/panel_darwin.go,menubar/quota.go,quotaview/key_budget.go,tui/sessions.go,tui/settings.go,tui/settings_editor.go,tui/quota.go}`, their quota/settings tests, `README.md`.

- [x] Add failing TUI keyboard/paste tests for Tab changing key type, masked and empty initial input, Esc discarding both values, successful save immediately using the new reader on opening `:quota`, failed save leaving the previous reader active, and empty save returning to the environment. Build test providers with synthetic responses. Extend quota tests for a delayed old reading and for the distinct account label, including zero and errors.
- [x] Replace the old budget port at all composition and UI sites. Render the shared display according to reader type. Only key-budget mode can show **no limit configured** or a reset period. Retain the last reading across refresh errors for the same reader, not across replacements; remove the old port and unused model after migration.
- [x] Add a type selector to the existing masked editor. Start the draft on the current type or API if unset; Tab toggles type. Enter saves the pair and installs the returned reader only on success. Reset the budget state and increment its generation without resetting other quota data. Any in-flight billing result from an earlier generation is discarded; if `:quota` is open, fetch the new reader when the old work completes. Do not trigger quota network requests from saving.
- [x] Preserve the daemon's poll cadence and startup snapshot; prove the startup reader still uses its original key after a save. Document the two modes and daemon restart in the README.
- [x] Run `GOPROXY=off go build -mod=readonly ./...`, `GOPROXY=off go vet -mod=readonly ./...`, `GOPROXY=off go test -mod=readonly -race ./...`, and `git diff --check`. Use a synthetic PTY smoke if needed; no calls to the live API.

## Verification

- OpenRouter fixture tests verify the exact endpoint and bearer mode, the credits calculation, failure without endpoint fallback, and immutable startup readers.
- TUI fixture tests cover masked type selection, apply-on-save, fallback, and delayed results after a switch. The built CLI also passed an isolated PTY check with fake CLIs and a local proxy that denied all external connections.
- Build, vet, full race suite (489 tests), Linux arm64 cross-build, and diff whitespace check passed. The live OpenRouter API and AppKit rendering were not exercised.
