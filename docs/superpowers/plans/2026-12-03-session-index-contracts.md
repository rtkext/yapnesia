# Session Index Contracts Implementation Plan

**Goal:** Define reusable index units and ports that a provider can adopt one projection at a time.

**Architecture:** Keep normalized units in `internal/domain/entity` and typed source/persistence contracts in `internal/application/ports`. Use existing session and usage types; do not extend live repositories or change their wiring.

**Tech Stack:** Go. No storage dependency changes.

**Spec:** `docs/superpowers/specs/2026-12-03-session-index-design.md`

- [x] Declare the three projections, store scope, and typed batch in `internal/domain/entity/session_index.go`.
- [x] Declare independent source ports and the atomic checkpoint/write port in `internal/application/ports/session_index.go`. Document how to add a projection in `AGENTS.md`.
- [x] Verify the repository compiles and the existing race suite passes. Runtime tests for rollback, replay, and deletion belong with the first concrete store.
