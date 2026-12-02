# TUI Codex History Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans and superpowers:test-driven-development. Work in the existing master as approved for the ass rollout; do not stage or commit.

**Goal:** Wire real Codex sessions and transcripts into `ass run`.

**Architecture:** Fx supplies existing Getter and Inspector interfaces; a Bubble Tea model turns their results into widget rows and blocks.

**Tech Stack:** Go 1.25.8+, existing Bubble Tea v2, Glamour v2, Fx.

**Spec:** [Codex history in the TUI](../specs/2026-12-02-tui-codex-history-design.md)

## Review Focus

- Out-of-order inspection completion after rapid navigation.
- Unknown message count versus a known zero; size must come from stat, not transcript reads.
- No fake rows when the store is absent or unreadable.
- Preserve focus, scroll, and preview toggle behavior verified by existing TUI tests.
- Run validation with synthetic Codex logs only.

### Task 1 — Wire the existing split to Codex

- [x] Extend the repository contract test to assert source byte size on List and Get; add `SessionMetadata.SizeBytes int64`, populated from the already-read stat on both paths.
- [x] Adapt the existing TUI interaction tests to use in-memory Getter/Inspector stubs. Keep coverage for focus, scroll and pane toggle. Add stale result and unknown-to-known count coverage. Observe failures before the new model behavior is implemented.
- [x] Replace demo data with the asynchronous list and selection commands; map metadata and transcript blocks. Keep selection request cancellation, state rendering, and widget reuse in the entrypoint.
- [x] Pass use cases from Fx through the existing CLI run path, and update the README.
- [x] Run focused tests, the full race suite and build. Smoke-test the CLI with temporary synthetic data if available. Preserve unrelated work and do not commit.


## Verification

- Drive asynchronous list and selected transcript commands in tests, including stale completion while a newer inspection is pending, lazy counts including zero, and clicking a visible row in a scrolled list.
- Offline `go test -mod=readonly -race -count=1 ./...` and `go build -mod=readonly ./...` passed.
- A PTY run used a synthetic `CODEX_HOME` to verify rows, initial and next transcripts, toggled tool output, and a clean quit. The harness drains the PTY during shutdown so the final screen flush cannot block.
