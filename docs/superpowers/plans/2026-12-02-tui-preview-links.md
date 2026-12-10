# Preview links implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Pick and open transcript links without changing the selected session.

**Architecture:** `pkg/tui` extracts Markdown links and renders a read-only text viewport. The TUI swaps the left pane while a use case resolves the selected target and an infrastructure adapter reads files or opens the browser.

**Tech stack:** Go, existing Goldmark, Bubble Tea/Bubbles, Fx, OS default browser launcher.

**Spec:** `docs/superpowers/specs/2026-12-02-tui-preview-links-design.md`

## Review focus

- Raw transcript contents never launch programs or read files without confirmation.
- Non-web schemes, remote file authorities, malformed links, and special files are rejected.
- Relative paths use the selected session's cwd, and line jumps remain valid when the file is short or truncated.
- Esc and stale load results do not replace the catalog or move selection.

### Task 1: Targets and host adapter

- [x] Test `NewPreviewLinkUseCase(...).Execute(ctx, cwd, href)` against a fake `ports.PreviewLinkHost` for web, path, anchors, and rejection. Test `linkhost.Host.ReadText` on temporary UTF-8, binary, and symlink fixtures; test the browser launch with a fake executable on PATH. Verify RED.
- [x] Add the use case, port, and a `LinkedFile` result. Add one bounded local reader backed by `sessionfiles.ReadPrefixLines` and a platform browser adapter using argument-vector exec. Wire via Fx.
- [x] Run focused use-case and adapter tests.

### Task 2: Reusable preview support

- [x] Test `Preview.Links()` Markdown and code-fence boundaries and `TextPreview` line visibility and terminal sanitization. Verify RED.
- [x] Use Goldmark's AST and Linkify to collect links from agent blocks. Add a read-only, line-numbered viewport in `pkg/tui`.
- [x] Run `go test ./pkg/tui`.

### Task 3: TUI interaction and CLI

- [x] Test Enter, selection, file and browser completion, and Esc through Bubble Tea messages. Verify RED.
- [x] Add a left preview-links panel; capture cwd, handle a cancellable link command, and keep preview/focus state. Inject the use case into `Run`; document keys and supported links.
- [x] Run the full suite, build, and a PTY smoke with a local file and stubbed browser launcher. Leave implementation changes in the current checkout.

## Verification

- Review cases covered by regression tests: extensionless and dotfile line links; invalid URL ports and query escapes; binary controls; picker opened too early; pending link canceled when the session disappears.
- `go test ./... -count=1` (127 tests), `go build ./...` and `git diff --check` passed. A PTY smoke verified the two-pane picker and file jump, Esc restoration, and exact URL delivery to a stub browser launcher.
