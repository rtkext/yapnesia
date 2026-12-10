# Performance coverage implementation plan

**Spec:** [Large session and terminal test coverage](../specs/2026-12-03-performance-coverage-design.md)

- [x] TUI: load deterministic catalogs of up to 100,000 sessions. Assert viewport bounds and end-to-end keyboard navigation at scale. Benchmark view and scrolling at 1,000, 10,000 and 100,000 rows, separating setup from steady-state frames.
- [x] SQLite: extend the existing 20,000-session baseline with full listing, indexed preview/search and a bounded incremental update. Check that results and the advancing checkpoint agree with the fixture; keep seeding outside measured work.
- [x] PTY: exercise the built application against a synthetic provider journal with an isolated home. Check Unicode, profile-specific SGR behavior, resize, :q, and restoration of terminal state without GUI. Offer a CI-friendly make target using Python standard library only.
- [x] Run the targeted tests, benchmark smoke and PTY matrix. Document local commands, scale and limitations.

## Validation notes

- Full Go race suite and benchmarks passed; the headless PTY matrix passed on macOS and Linux ARM64.
- The CLI dropped a decomposed accent in PTY output on both systems, even with DEC 2027 enabled. The reusable preview itself preserved the accent in a diagnostic. The smoke fixture covers precomposed accents, Cyrillic, CJK and ZWJ emoji; the decomposed accent issue is separate from this coverage change.
