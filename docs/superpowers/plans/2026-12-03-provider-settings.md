# Provider Settings Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans.

**Goal:** Inspect and configure each provider’s binary and history path, with an explicit restart requirement.

**Architecture:** Typed settings and inspection ports feed a startup snapshot. Infrastructure resolves the effective paths; TUI edits the saved settings and probes independently of the active adapters.

**Tech Stack:** Go, Fx, Bubble Tea, existing TOML repository.

**Spec:** `docs/superpowers/specs/2026-12-03-provider-settings-design.md`

- [x] Define provider paths and inspection ports; add per-provider TOML storage without clobbering the table or preview. Check blank/reset and malformed documents.
- [x] Resolve native defaults and manual paths, probe versions with cancellation/time and output bounds, and test with local fixtures.
- [x] Mount the provider sections in the shared `:config` list; verify missing CLI, manual paths, cancellation, and `restart required` only when saved paths differ from the startup snapshot.
- [x] Wire resolved snapshots into the provider readers, native commands, and index scopes; exercise change on restart in an Fx fixture. Document use and run the complete race suite and build.

## Verification

- `go test -mod=readonly -race ./...`, `go build -mod=readonly ./...`, and `git diff --check` passed.
- A PTY smoke test with disposable Codex journals and fake CLI binaries verified auto detection, save of both manual paths, the `restart required` label, and the change of indexed history after relaunch.
