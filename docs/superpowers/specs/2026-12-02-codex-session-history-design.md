# Codex session history

## Goal

Declare the application contracts first, then implement a read-only Codex history repository. Listing returns metadata without reading transcripts. Inspecting one session reads its metadata and ordered conversation and tool activity. No CLI commands or TUI changes in this slice.

## Layout

Follow Cluster: move the old `internal/usecase` module to `internal/application/usecases`; compose it in `internal/application/module.go`; reference `application.Module` in the CLI composition root. Keep outbound ports in `internal/application/ports`, shared session types in `internal/domain/entity`, and the Codex implementation in `internal/infrastructure/codex`. Do not copy unused Cluster layers or server code.

## Approaches

- Chosen: one typed `SessionRepository` contract and separate Fx-registered implementations. Storage and decoding remain inside each adapter.
- Rejected for now: per-provider ports for identical operations, or a byte-stream port plus a separate decoder. Both make the application layer know more about the source without supporting a new use case.

`SessionRepository` has `Source()`, `List(ctx)`, and `Get(ctx, id)`. Fx supplies the `session_repositories` group. Getter routes by source; Inspector uses `SessionRef{Source, ID}`. Unknown sources, duplicate adapters for one source, and missing IDs must not fall through to another source.

## Bulk filesystem reading

Use a provider-neutral `internal/infrastructure/sessionfiles` package for a rooted directory walk, bounded parallel reads, and buffered line iteration with early stop. Limit inspection to the file size observed at open. The adapter supplies the filename filter and JSON decoder. The first slice does not maintain a persistent index or a metadata cache.

## First adapter

Use `CODEX_HOME` (default: `~/.codex`). Discover ordinary `rollout-*.jsonl` in `sessions` and `archived_sessions`; skip symlinks. Derive ID, start time, and working directory from `session_meta`; inspection may fill the initial model from `turn_context`. List newest first and prefer the active copy if an ID also exists in the archive. Accept an absent history directory as an empty catalog.

Parse messages, tool calls and tool results from `response_item` in file order. Do not duplicate display copies from `event_msg`. Preserve structured tool input/output as text. Ignore a trailing incomplete JSON record from a running session; return an error for malformed complete records. Read within the Codex root, check context cancellation, and bound each record while reading. No provider SDK, new dependency, `.zst` decoding, compaction stitching, or quota tracking.
