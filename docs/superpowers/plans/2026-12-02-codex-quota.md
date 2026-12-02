# Codex Quota Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans for inline execution.

**Goal:** Add the dynamic `:quota` view for Codex time windows.

**Architecture:** A quota use case reads an injected repository; the Codex adapter normalizes its OAuth, CLI-RPC and historical observations. The TUI owns view cancellation, observation display and the visible refresh loop.

**Tech Stack:** Go stdlib, Bubble Tea, Fx.

**Spec:** [Codex quota screen](../specs/2026-12-02-codex-quota-design.md)

## Global Constraints

- Current branch, no new dependencies, no interactive probe, no real authenticated test requests.
- Use the existing Codex home resolution; never show credentials, process output, or response bodies in UI errors.

## Review Focus

- A weekly window may occupy the primary slot and a missing percentage is not 0%.
- HTTP 429 suppresses both live sources until retry; other live errors permit fallback.
- Incomplete journals, unrelated RPC notifications, and malformed responses cannot fabricate data.
- Closing the view stops pending reads and ignores late replies.

## Tasks

- [x] Pin source order, rate-limit behavior, window routing, and bounded historical fallback in adapter tests; implement the quota port and Codex adapter.
- [x] Pin the command and visible refresh lifecycle in TUI tests; implement the screen, Fx wiring and docs.
- [x] Run the complete race suite, build, and check the diff.
