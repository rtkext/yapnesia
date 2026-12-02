# Configurable activity time implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Configure the session table's last-activity column as a timestamp with a Go layout or a live relative label.

**Architecture:** A typed table settings value flows through the existing use case and TOML port. The TUI edits the complete draft and formats visible rows from the activity timestamps it already receives.

**Tech Stack:** Go time, Bubble Tea/Bubbles, Fx, existing TOML codec.

**Spec:** `docs/superpowers/specs/2026-12-02-tui-date-format-design.md`

## Global constraints

- Keep `[table].columns` and the existing file location. Missing mode/layout keys take defaults; explicit invalid settings are not silently overwritten.
- Keep session order, selection, and transcript timestamps intact. Updating elapsed labels must not trigger disk reads.
- Work in the shared checkout because the existing TUI and settings code are uncommitted; do not stage other work.

## Review focus

- Column-only TOML loads with default mode/layout; invalid saves leave the existing document alone.
- A successful draft applies both settings immediately and survives reopening; keyboard field changes must retain earlier edits.
- Relative time is based on actual activity (including a newer selected-session update), not the refresh timer. Unknown and future values remain understandable.
- Long layouts are clipped to available width; headers and rows align without consuming all space needed for the session title.

### Task 1: Validated settings and legacy TOML

Files: `internal/domain/entity/table_settings.go`, `internal/application/ports/settings_repository.go`, `internal/application/usecases/settings{,_test}.go`, `internal/infrastructure/settings/repository{,_test}.go`.

- [x] Update existing boundary tests for `entity.TableSettings` and add defaults/backward compatibility, invalid mode/format, and round-trip cases. Run focused application and repository tests for RED.
- [x] Use `Load(ctx, defaults)` / `Save(ctx, settings)` on the repository port. Default to `timestamp` and `02-01-06 15:04`; preserve `columns` as a required on-disk key; apply validation in the use case and reuse atomic TOML writes.
- [x] Run the settings use-case and adapter tests for GREEN.

### Task 2: Editor and formatted activity column

Files: `internal/entrypoint/tui/settings{,_test}.go`, `sessions{,_test}.go`, `activity_time{,_test}.go`, `README.md`.

- [x] Test focus traversal, invalid/valid drafts and persisted values through Bubble Tea messages. Test relative-time boundaries and date column layout with a long mask. Update the existing activity-date assertion to distinguish update time from start time. Run focused tests for RED.
- [x] Reuse the text input with a three-field draft; Enter saves, Esc cancels, Tab cycles. Derive dates from visible rows' latest known activity, size the DATE column consistently, and schedule an in-memory tick for relative mode.
- [x] Document examples, run the full suite and build, and check editing and display in a PTY with temporary local files.

## Verification

- Focused application, TOML adapter, and TUI tests plus `git diff --check` passed. A compiled CLI PTY run verified a legacy file, Tab editing, relative display, persisted layout, and immediate switching to that custom timestamp.
- The current shared checkout has in-progress quota code: full tests and build fail in `internal/infrastructure/codex/quota.go` on missing quota helpers. No quota code was edited for this feature.
- Implementation changes are unstaged in the shared checkout.
