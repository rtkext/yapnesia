# Codex Session Groups Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans for inline execution.

**Goal:** Group Codex subagents under their recorded parents and toggle the selected group with Space.

**Architecture:** Keep the catalog flat. Add a provider-qualified parent reference to session metadata, and derive the visible rows and folding state in the TUI.

**Tech Stack:** Go, Bubble Tea, existing Codex JSONL reader.

**Spec:** Follow the Codex hierarchy behavior discussed with the user, using only explicit parent links.

## Global Constraints

- Use the current branch; no new dependencies or full transcript reads for grouping.
- Groups start collapsed. Missing parents and invalid links do not hide sessions.

## Review Focus

- A child's own ID wins over `session_id`; ordinary forks remain independent.
- Indirect descendants, missing parents, and cycles cannot disappear from the catalog.
- Navigation and preview target the visible row after folding and catalog refresh.
- Reordering does not clear a group's folding state or reload an unchanged preview.

## Tasks

- [x] Pin explicit parent extraction in Codex repository tests, then expose it in `SessionMetadata`.
- [x] Pin folding, refresh, and invalid-link behavior in TUI tests, then build the visible rows and bind Space.
- [x] Update the README and run the complete race suite and build.
