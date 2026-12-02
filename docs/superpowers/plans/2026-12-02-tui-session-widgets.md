# Agent Session TUI Widgets Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Add reusable list rows, a live status bar and a Codex-style read-only preview, and demonstrate them via `make run`.

**Architecture:** `pkg/tui` renders generic cells, segments and transcript blocks. `internal/entrypoint/tui` owns demo data, selection, key bindings and composition. The preview renders Markdown before `Split` joins the two panes.

**Tech Stack:** Go 1.25.8, Bubble Tea v2, Lip Gloss v2, Bubbles Viewport v2, Glamour v2, `x/ansi`.

**Spec:** [Agent Session TUI widgets](../specs/2026-12-02-tui-session-widgets-design.md)

## Global Constraints

- Shared components do not import `ass/internal`. Preserve the existing CLI commands and concurrent work on the history adapter.
- Demo uses synthetic data. No live agent, disk access, or history provider wiring.
- Use `GOPRIVATE=git.p.rtsl.onl GOAUTH=netrc GOPROXY=https://goproxy.cn,direct` for dependency resolution. Do not copy or modify credentials.

## Review Focus

- Wide characters and independent field styling must not push a row beyond its allotted width (Task 1).
- Replacing status segments must not leave the old text visible (Task 1).
- Hidden preview must free pane width without removing the status bar (Task 2).
- Long transcripts must scroll; switching sessions must reset the offset (Task 2).
- Raw terminal escapes and Markdown reflow must not corrupt adjacent rows (Task 2).

### Task 1: Cells and status segments

**Files:** `pkg/tui/row.go`, `pkg/tui/statusbar.go`, `pkg/tui/row_test.go`, `pkg/tui/statusbar_test.go`, `go.mod`, `go.sum`.

**Interfaces:** `Cell{Text string, Width int, Foreground color.Color, Background color.Color}` (`Width == 0` uses the natural width); `RenderRow(cells []Cell, width int) string`; `(*StatusBar).SetSegments([]Cell)` and `(StatusBar).View(width int) string`.

- [x] Resolve `charm.land/lipgloss/v2@v2.0.0`. Write tests `TestRenderRowStylesAndFits` (different color pairs, wide text; ANSI-aware width within limit) and `TestStatusBarReplacesSegments` (new text visible, old text absent). Run `go test ./pkg/tui` and check that the new API is missing.
- [x] Implement the row and segmented status bar. Clip or pad in display columns, style each cell independently, and render separators without Nerd Font glyphs. Run `go test ./pkg/tui` and confirm both tests pass.

### Task 2: Transcript preview and demo composition

**Files:** `pkg/tui/preview.go`, `pkg/tui/preview_test.go`, `pkg/tui/split.go`, `internal/entrypoint/tui/demo.go`, `internal/entrypoint/tui/demo_test.go`, `go.mod`, `go.sum`, `README.md`, `build/Dockerfile`.

**Interfaces:** `Block{Kind BlockKind, Label string, Timestamp string, Body string}` with User, Agent and Tool kinds; `NewPreview() Preview`; `(*Preview).SetBlocks([]Block)`, `Resize(width, height int)`, `Toggle()`, `ToggleTools()`, `ScrollPages(delta int)`; `(Preview).Visible() bool` and `View() string`. Export `SplitWidths(width int) (left, right int)` for consistent pane sizing; existing `Split` receives already-rendered right lines.

- [x] Resolve `charm.land/bubbles/v2@v2.0.0` and `charm.land/glamour/v2@v2.0.0`. Write tests for Markdown reflow, no raw escape sequences in output, collapsed/expanded tool output, and scroll reset when changing blocks. Extend the demo test to check `p` removes preview, widens list, and preserves the bottom bar. Run `go test ./pkg/tui ./internal/entrypoint/tui` and verify the new contracts fail before implementation.
- [x] Implement preview with Glamour and Viewport; clip pane lines rather than wrapping already-rendered Markdown again. Wire selection, width/height and keys `p`, `o`, `PgUp`, `PgDn`. Keep raw source separate from terminal display text; use plain text fallback if Markdown rendering fails. Align local and Docker Go version and document keys.
- [x] Run `go mod tidy`, `go test ./...`, `go build ./...` and `git diff --check`. Run the demo in a PTY at wide and narrow sizes; exercise selection, preview toggle, scrolling, expansion and quit.
