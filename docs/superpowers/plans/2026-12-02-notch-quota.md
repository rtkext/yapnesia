# macOS Notch Quota Implementation Plan

**Goal:** Add `ass daemon` with up to two compact quota wings.

**Architecture:** Reuse the Fx-provided Codex quota reader. Isolate selection and polling from a Darwin/cgo AppKit panel; the panel only receives labels.

**Spec:** `docs/superpowers/specs/2026-12-02-notch-quota-design.md`

- [x] In `internal/entrypoint/menubar`, add tests for one or two active providers, weekly-only, unknown vs zero, ties, stable order and stale refresh. Run red, implement the selection and polling in Go, then run green.
- [x] Build a native AppKit panel on the main OS thread. Add an unsupported-platform CLI test before wiring `ass daemon` through Fx; document manual startup and shutdown in `README.md`.
- [x] Run the complete Go suite with the race detector, then build on macOS with and without cgo and cross-build on Linux. Check `daemon --help` and the unsupported-platform result without live quota requests.

Verification: 113 Go tests passed with `-race`; macOS (with and without cgo) and Linux/amd64 builds passed. A macOS smoke run made the one-wing panel visible from a synthetic weekly-only JSONL fixture and exited cleanly on SIGTERM, with no live credentials or Codex executable.

## Geometry and provider badges

- [x] Extend the quota labels test for mirrored ASCII badges; add geometry cases for an offset display, unequal space on each side and a notchless screen.
- [x] Implement pure geometry in `layout.go` and use those rectangles in the AppKit panel. Mirror badge placement and constrain label text to its wing.
- [x] Verify the Go test suite and macOS/Linux builds. Smoke-check the AppKit panel with a local synthetic quota.

Verification: native smoke with synthetic providers confirmed 104 pt per wing and no reserved right wing when only one provider is active. The Go geometry tests include asymmetric hardware-notch measurements and offset display coordinates.
