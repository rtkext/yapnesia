# Codex Session History Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans for each task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the first read-only history catalog and session inspector for Codex.

**Architecture:** Match Cluster's application package layout. Use cases dispatch through a source-indexed collection of typed repositories supplied by Fx. Only the Codex adapter touches files and native JSONL.

**Tech Stack:** Go 1.25.5+, standard library, existing Uber Fx.

**Spec:** [Codex session history](../specs/2026-12-02-codex-session-history-design.md)

## Global Constraints

- Declare contracts before implementing behaviors; move the old application module rather than keeping two.
- No new dependencies, CLI commands, TUI changes, or writes to agent history. Preserve concurrent edits. No commits unless requested.
- Only modern plain Codex rollouts are in scope. Use synthetic fixtures; never read real home-directory history in tests.

## Review Focus

- Same native ID across sources: getter and inspector dispatch explicitly (Task 1).
- Duplicate source adapters: reject during construction, not by Fx group order (Task 1).
- Missing directory or unknown session: empty list versus `ErrSessionNotFound` (Task 2).
- Active duplicate and archived copy: choose the active one; List must not parse later content (Task 2).
- Incomplete tail, bad complete record, or symlink: tolerate the first, report the second, do not read outside the root (Task 2).

### Task 1 — Move the application module and declare contracts

**Files:** create `internal/domain/entity/session.go`, `internal/application/ports/session_repository.go`, `internal/application/usecases/session.go`, `internal/application/usecases/session_test.go`, `internal/application/module.go`; move `internal/usecase/module.go` to `internal/application/usecases/module.go`; update `internal/entrypoint/cli/module.go`.

- [x] Declare `entity.SessionSource string` with `SessionSourceCodex = "codex"`; `SessionRef{Source SessionSource, ID string}`; `SessionMetadata{Ref SessionRef, StartedAt time.Time, CWD string, Model string}`; `SessionEntry{Kind string, Timestamp time.Time, Role, Text, ToolName, CallID string}`; `SessionInspection{Metadata SessionMetadata, Entries []SessionEntry}`. Entry kinds: `message`, `tool_call`, `tool_result`. Empty time/model means unknown.
- [x] Declare `ports.SessionRepository` with `Source() entity.SessionSource`, `List(context.Context) ([]entity.SessionMetadata, error)`, `Get(context.Context, string) (entity.SessionInspection, error)`, and `ports.ErrSessionNotFound`. Declare `SessionGetterUseCase.Execute(context.Context, entity.SessionSource) ([]entity.SessionMetadata, error)` and `SessionInspectorUseCase.Execute(context.Context, entity.SessionRef) (entity.SessionInspection, error)`.
- [x] Write `TestSessionUseCasesRouteBySource` with fake `codex` and `other` repositories sharing ID `same`: list for Codex yields only the Codex row; inspect `{other, same}` yields the other repository's content; unset/missing source satisfies `errors.Is(err, ErrUnsupportedSessionSource)`. Write `TestSessionUseCasesRejectDuplicateSource`: two Codex adapters return a constructor error.
- [x] Run `go test ./internal/application/...`; expect red until routing is implemented.
- [x] Provide `NewSessionGetterUseCase(repos []ports.SessionRepository) (SessionGetterUseCase, error)` and `NewSessionInspectorUseCase(repos []ports.SessionRepository) (SessionInspectorUseCase, error)`, sharing source validation and lookup. Pass context and errors through. Annotate constructors with `fx.ParamTags("group:\"session_repositories\"")`. Compose `usecases.Module` in `application.Module`; load `application.Module` from the existing CLI composition root, not CLI handlers.
- [x] Run `go test ./internal/application/...`; expect routing and duplicate-source tests to pass.

### Task 2 — Codex JSONL repository and Fx registration

**Files:** create `internal/infrastructure/codex/{session_repository.go,rollout.go,module.go,session_repository_test.go,inspection_test.go}`; add `internal/infrastructure/sessionfiles/{scan.go,reader.go,open_unix.go,open_other.go,reader_test.go,reader_unix_test.go}`; update `internal/infrastructure/module.go` and add `internal/application/session_integration_test.go`.

- [x] Write `TestRepositoryListAndGet`: an active `id=new` at 2026-12-02 and an archive `id=old` at 2026-12-01 produce `[new, old]`. A second archived `id=new` with a different CWD does not replace the active copy. Inspect `new` and assert CWD, first model, ordered message/call/result, matching tool call ID, and no duplicate `event_msg` message. Write `TestRepositoryWithMissingHistory`: no history directory gives zero rows; inspecting `missing` satisfies `errors.Is(err, ports.ErrSessionNotFound)`.
- [x] Write `TestRepositoryListDoesNotReadTranscript`: a valid header followed by malformed newline-terminated JSON lists successfully, but Get reports an error. Add `TestRepositoryIgnoresIncompleteTail` (same valid entries with and without a torn final record), `TestRepositorySkipsSymlinks` (a rollout symlink targeting a file outside the root is not listed), and `TestRepositoryHonorsCancellation` (canceled context returns `context.Canceled`).
- [x] Write `TestCodexHistoryFxComposition` using `fx.Populate`, `application.Module`, and `infrastructure.Module`: point `CODEX_HOME` to a fixture root via `t.Setenv`, obtain both use cases, list one Codex session, then inspect its content.
- [x] Run `go test ./internal/infrastructure/codex ./internal/infrastructure/sessionfiles ./internal/application/...`; expect red until adapter and registration exist.
- [x] Implement `codex.NewSessionRepository(home string) *SessionRepository`, satisfying `ports.SessionRepository`. Discover matching files using root-relative filesystem operations (`os.OpenRoot`); skip non-regular entries. Reuse header discovery in List/Get; limit List to the first nonblank record. Use active before archive, then newest file modification time and path as a stable tiebreaker for duplicate IDs within one directory tree. Sort by start date descending, then ID ascending. Do not derive a path from the incoming ID.
- [x] Implement the provider-neutral disk toolkit: up to eight metadata workers, a bounded queue, cancellation, and a buffered reader limited to the opening file size. Test early stop before an oversized second record and error when that record is read.
- [x] Inspect matched files with bounded line reads (16 MiB per record; explicit error above cap). Decode header and first model, map `response_item` message/function/custom tool records, and keep structured tool arguments/results as JSON text when not strings. Only ignore invalid JSON at an unterminated EOF tail. Wrap decode and I/O errors with path and, when available, line number.
- [x] Register the adapter in `codex.Module` via `fx.As(new(ports.SessionRepository))` and `fx.ResultTags("group:\"session_repositories\"")`. Resolve default Codex home at construction; do not scan during Fx startup. Include `codex.Module` in `infrastructure.Module`.
- [x] Run `go test ./internal/infrastructure/codex ./internal/infrastructure/sessionfiles ./internal/application/...`, then `go test ./...` and `git diff --check`. Confirm no Go import references `ass/internal/usecase` and no TUI files were altered by this work.

- [x] Measure `BenchmarkRepositoryList4096` with `-cpu 1,2,4,8 -benchtime=3x -count=3` and run the focused suite with `-race`. The benchmark excludes fixture creation and does not control the OS page cache.

## Verification

- `go test -mod=readonly -count=1 ./...` and `go test -mod=readonly -race -count=1 ./...` passed offline.
- Final review regressions went red to green: archival between lookup and read; malformed response items; in-root leaf symlinks; nonblocking rejection of FIFOs.
- 4,096 generated rollouts on an Apple M3 Pro, three trials each: median list time 582 ms (one worker), 360 ms (two), 418 ms (four), and 411 ms (eight). Fixture creation is excluded; OS cache and concurrent machine load are not controlled. No persistent or in-process history cache.

## Reader benchmark suite

```sh
go test ./internal/infrastructure/sessionfiles ./internal/infrastructure/codex \
  -run '^$' -bench '^(BenchmarkReadLines|BenchmarkRepository(List4096|Get8192))$' \
  -benchmem -benchtime=250ms -count=3
```

The reader benchmarks time open-to-first-record and full reads of 8 MiB with
512-byte or 128 KiB lines. The Codex benchmarks time listing 4,096 rollouts
and inspecting one rollout with 8,192 messages, including JSON decoding.
Fixtures are synthetic and built before timing. These measurements do not
control the OS page cache or measure cold-disk throughput.
