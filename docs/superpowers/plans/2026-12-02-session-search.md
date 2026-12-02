# Session search implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add Vim-style search that ranks sessions instead of hiding them or jumping the selection.

**Architecture:** Compile LIKE-style patterns in the application layer. The TUI ranks metadata while typing; on Enter a use case delegates a streaming scan to the Codex repository and returns source-qualified matches.

**Tech Stack:** Go stdlib, Bubble Tea/Bubbles, Fx; no new dependencies.

**Spec:** `docs/superpowers/specs/2026-12-02-session-search-design.md`

## Global constraints

- Keep activity ordering for ties, all nonmatches in the catalog, and the same selected session and preview.
- Use only local session files. Keep search-specific state outside `pkg/tui`.
- The feature builds on the uncommitted catalog, groups, and TUI in the shared checkout; keep other changes untouched and unstaged.

## Review focus

- Literal regex metacharacters, escaped wildcard characters, and Unicode `_` behave as specified.
- Injected preambles, tool I/O, and matches crossing message boundaries are excluded.
- An unreadable requested transcript does not discard other successful matches.
- Cancellation, stale scan completion, and escaping a draft never change accepted results unexpectedly.
- A match in a folded descendant raises its group; clearing search restores folds without losing the selected session.

### Task 1: Matching and use case

Files: `internal/application/usecases/session_search{,_test}.go`, `internal/application/ports/session_transcript_repository.go`, `internal/application/transcript/message.go`.

- [x] Test literal, case, wildcard, Unicode, escaped patterns, and the visible-message boundary in the use case. Run focused application tests for RED.
- [x] Implement `CompileSearchPattern(string) (SearchPattern, error)` and `SearchPattern.Match(string) bool`. Implement `NewSessionSearchUseCase([]ports.SessionTranscriptRepository)` and `Execute(context.Context, SearchPattern, []entity.SessionRef) (map[entity.SessionRef]bool, error)` using `MatchTranscripts(context.Context, []string, func(entity.SessionEntry) bool) ([]string, error)` per source. Share `transcript.MessageText` with preview.
- [x] Run `go test ./internal/application/...` for GREEN.

### Task 2: Streaming scan and Fx

Files: `internal/infrastructure/codex/session_search{,_test}.go`, `internal/infrastructure/codex/module.go`, `internal/application/usecases/module.go`.

- [x] Test requested IDs only, active/archive deduplication, partial failures and cancellation against local rollout fixtures. Run focused adapter tests for RED.
- [x] Implement `MatchTranscripts` on `*SessionRepository` using one header catalog lookup, identity checks and early exit after a matching entry; aggregate partial failures without losing hits. Wire the additional repository interface and use case through Fx.
- [x] Run `go test ./internal/infrastructure/...` for GREEN.

### Task 3: Live sort, command lifecycle, and UX

Files: `internal/entrypoint/tui/session_search{,_test}.go`, `sessions.go`, `session_groups.go`, `settings.go` and constructor callers, `internal/entrypoint/cli/handlers.go`, `README.md`.

- [x] Drive `/`, Escape, Enter, and `:c` through Bubble Tea messages. Verify draft ordering, scan-only matches, selection and folding, and rejection of results delivered after clear. Run focused UI tests for RED.
- [x] Add search mode to the existing input; own draft, accepted query, and scan generation in the TUI. Feed stable ranked indices and temporary expansion into group traversal; keep the cursor by `SessionRef` and show the top after reordering. Display active and partial-search status without key hints.
- [x] Inject through the CLI; document examples, verify the full suite and build, and smoke-test the compiled CLI in a PTY with local fixtures.

## Verification

- Review exposed two cases: Enter before the first catalog load and an unreadable history directory. Both reproduced before the fix and are covered by tests.
- `go test ./... -count=1`, `go build ./...`, and `git diff --check` passed. A PTY run used synthetic Codex rollouts and verified metadata reordering, a transcript hit through Fx after Enter, `:c`, and clean exit.
- Implementation changes are unstaged in the shared checkout.
