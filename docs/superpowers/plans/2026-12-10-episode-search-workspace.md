# Episode Search Workspace Implementation Plan

> **For agentic workers:** Use test-driven development and verify the full suite before handoff.

**Goal:** Replace the one-shot episode popup with an editable search workspace, session results, and matched episode previews.

**Architecture:** Keep ranked episodes and scope/revision checks. Include each matched episode's transcript range and the catalog activity time with its result; group matched episodes by scoped session in the TUI. Reuse the text input, row renderer, date formatter and scrollable preview.

- [x] Prove the index returns the full matched episode range and the same activity instant as the catalog. Keep rank and exact search semantics unchanged.
- [x] Cover opening without running a query, editing and replacing submissions, a session with multiple matching episodes, preview focus, brand/time rendering and full transcript navigation.
- [x] Document `:search` and verify the race suite and POSIX terminal smoke test.

Verification: 528 race-enabled Go tests passed; the PTY suite passed in all three terminal profiles and exercised the search workspace with synthetic local history.
