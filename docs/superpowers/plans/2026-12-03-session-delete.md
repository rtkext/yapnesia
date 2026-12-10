# Session deletion implementation plan

**Goal:** Delete one selected main session through its provider after explicit confirmation in `:delete`.

**Architecture:** `ports.SessionDeleter` is an optional Fx capability, separate from read-only session repositories and resume. The use case gates unsupported sources and subagents. The TUI pins the displayed target, uses the existing popup, and refreshes the catalog/search/preview only after the provider confirms removal.

- [x] Exercise the TUI consent, cancellation, stale selection and catalog refresh paths with an in-memory provider. Add the port, use case, popup, and entrypoint wiring. Invalidate the local index after native confirmation.
- [x] Validate native deletion for Codex, OpenCode V2, and Antigravity CLI with isolated fixtures and exact store/ID checks. Leave Kimi unregistered because native deletion can leave separately indexed children. Leave Antigravity Desktop unregistered.
- [x] Document provider requirements and the feature contract in README/AGENTS. Run race tests, build, and diff checks without using live history for deletion.

**Non-goals:** Mass deletion, restore, removing intentionally preserved artifacts, directly mutating agent databases or files, and rolling back changes made in project directories.
