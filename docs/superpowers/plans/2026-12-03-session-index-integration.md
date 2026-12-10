# Session Index Integration Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans.

**Goal:** Use the index for TUI startup, inspection, search, and statistics without blocking live refresh.

**Architecture:** Add read operations to the existing write port, implement a disposable SQLite read model, and orchestrate bounded synchronization from background TUI commands.

**Tech Stack:** Go, Fx, Bubble Tea, existing modernc.org/sqlite dependency.

**Spec:** `docs/superpowers/specs/2026-12-03-session-index-integration-design.md`

## Tasks

- [x] Define read contracts in `internal/application/ports/session_index.go`. Add a SQLite implementation in `internal/infrastructure/sessionindex`, with tests for scope isolation, atomic cursors, persisted progress, and exact time ranges.
- [x] Implement index-first use cases and bounded sync in `internal/application/usecases/session_index*.go`. Test cold empty/partial data, cache misses and errors, and independent projection scheduling.
- [x] Wire the TUI to read the first page, refresh committed projections in the background, and keep direct live preview polling. Test startup, incomplete stats, and preview refresh.
- [x] Wire Fx and CLI, document cache behavior, run package tests and full race suite, and measure startup catalog query and indexed stats on synthetic data.

## Verification

- `go test -mod=readonly -race ./...`, `go build -mod=readonly ./...`, and `git diff --check` passed.
- `go test -mod=readonly ./internal/infrastructure/sessionindex -run '^$' -bench BenchmarkSessionIndexReads -benchmem -benchtime=250ms`: with 20,000 catalog rows and 80,000 events on an Apple M3 Pro, the first 128 rows took 0.93 ms, last-hour usage 0.57 ms, and all-time usage 132 ms.
- A PTY smoke run with 512 synthetic Codex sessions showed the first session row in 36–44 ms with an existing index (five runs). This measures first visible rows, not readiness of the whole history.
