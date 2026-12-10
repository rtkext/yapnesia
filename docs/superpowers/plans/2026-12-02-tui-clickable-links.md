# Clickable preview links implementation plan

**Goal:** Activate rendered file and web links by left click and follow local symlinks to text files.

**Spec:** `docs/superpowers/specs/2026-12-02-tui-preview-links-design.md`

- [x] RED/GREEN `pkg/tui` hitboxes using the renderer's OSC 8 metadata, removing markers before terminal output. Check repeated labels, wrapping, Unicode cell positions, and scrolling.
- [x] RED/GREEN click routing in the preview pane: translate pane-local coordinates and reuse the picker’s asynchronous open command. Ordinary clicks remain focus-only.
- [x] RED/GREEN symlink resolution in `linkhost.ReadText`; keep regular-file, text, and size checks, including invalid or dangling targets. Leave session log readers unchanged.
- [x] Run the full suite, build, and PTY smoke with a synthetic symlink and browser launcher.

Verification: `go test ./... -count=1` (140 tests), `go build ./...`, and `git diff --check` passed. A PTY run sent real mouse events to a symlink reference and a web link with a stub browser launcher. Regression coverage includes entity-encoded terminal controls and local line links with non-URI basenames.
