# Episode Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Search local, ranked episodes and open a matched source chunk without changing exact session search.

**Architecture:** Derive a deterministic hierarchy from normalized cached transcripts. Publish bounded batches to a revision-checked SQLite projection and retrieve lexical and structural candidates. Fuse episode ranks in the application and open evidence in a read-only TUI view.

**Tech Stack:** Go, SQLite FTS5, Bubble Tea, existing transcript cache and TUI primitives.

**Spec:** [Episode search: local first version](../specs/2026-12-10-episode-search-design.md)

## Global Constraints

- Keep `/` and SQL-LIKE semantics unchanged. No provider changes, network, production inference dependency or MCP server.
- Scope every session by source, store and native ID. Evidence is valid only for its transcript revision.
- Build from normalized cached transcripts, cancellably. Never advance provider checkpoints for derived work.
- Use extracts and exact origin spans; do not generate summaries or duplicate full transcripts.
- Do not stage or commit the shared dirty checkout.

## Review Focus

- Same native ID in two stores; open using the evidence's scope.
- Results accepted after transcript replacement or deletion; fail closed.
- A long or misleading tool/Markdown entry; preserve valid byte offsets and don't infer boundaries from it.
- More matching chunks in a long episode; count only each channel's best rank.
- Partially built projection; results remain usable without claiming complete provider history.

### Task 1: Deterministic transcript projection

Files: `internal/domain/entity/episode.go`, `internal/application/transcript/episode.go` and tests.

- [x] Add failing tests for `BuildEpisodes(context.Context, []entity.SessionEntry) ([]entity.Episode, error)`: follow-ups reopen, explicit transitions preserve completion status, tools and fenced examples cannot split an episode, authored visible text produces exact UTF-8 spans.
- [x] Implement hierarchy and chunk kinds, extractive view flags, exact symbol/path references, and cancellable bounded text splitting.
- [x] Run `go test -mod=readonly ./internal/application/transcript`.

### Task 2: Published SQLite projection and ranked result

Files: `internal/application/ports/episode_search.go`, `internal/application/usecases/episode_search.go`, `internal/infrastructure/sessionindex/episode_{index,search}.go`, schema, index stream, and integration tests.

- [x] Add failing real-SQLite tests for `BackfillEpisodes(ctx, scope, limit)`, `EpisodeCandidates(ctx, scopes, query, limit)` and `ReadEpisodeEvidence(ctx, anchor)`: two-store duplicate IDs, best lexical candidate per episode, exact structure, bounded backfill, stale evidence, confirmed deletion and cancellation.
- [x] Build outside the write transaction and publish only against the current revision; remove derived FTS and hierarchy rows with their transcript. Queue bounded derived work alongside existing index sync.
- [x] Add the use case to fuse channel ranks, load only final snippets, and open the exact scoped snapshot; assert fusion and dedup on real candidates.
- [x] Run `go test -mod=readonly ./internal/infrastructure/sessionindex ./internal/application/usecases`.

### Task 3: Search command and preview navigation

Files: `internal/entrypoint/tui/episode_search.go`, command and modal routing, `pkg/tui/preview.go` if a reusable block-jump method is needed, and tests.

- [x] Add failing tests for routing `:search`, handling stale results, and focusing evidence late in a transcript. Reuse the picker and preview widgets.
- [x] Show ranked episodes and snippets; Enter loads the scoped read-only transcript at the evidence and Esc closes it. Keep exact search/session selection untouched.
- [x] Run `go test -mod=readonly ./internal/entrypoint/tui ./pkg/tui`.

### Task 4: Baseline and handoff

- [x] Measure ranked episode and evidence hits on labeled bilingual synthetic cases; record timing and index size and the RSS measurement scope. No model selection or production model dependency.
- [x] Document `:search`, its coverage and deterministic limitations; outline the later five-model comparison using the same labels.
- [x] Verify `go test -mod=readonly -race ./...` and `git diff --check`.

Ruling: use a durable scoped work queue and keyset seed instead of rescanning projected IDs; late code evidence is displayed literally so Markdown rendering cannot hide the match. Both are covered by regression tests.

Baseline on Apple M3 Pro (three synthetic sessions, 12 labeled queries): 8/12 episode top-1 and top-3, 8/12 original evidence top-3, 2/6 cross-language episode top-3, about 1.37 ms/query and 68 KiB across the derived SQLite objects. The test binary peaked at about 27 MiB RSS. This is a fixed fixture, not a production workload.
