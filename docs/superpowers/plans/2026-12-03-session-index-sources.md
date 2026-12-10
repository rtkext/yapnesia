# Session Index Sources

Implement the three source ports from `2026-12-03-session-index-design.md` for Codex, Kimi Code and OpenCode. Register their capabilities in the existing Fx group. This change does not add the persistent index or change TUI or daemon behavior.

- Use provider-native pagination: file traversal for Codex, the native journal or session directories for Kimi, and keyset paging over SQLite sessions for OpenCode. Keep the legacy OpenCode store readable. Do not page a fully parsed catalog.
- Reuse each provider's normalizers and usage accounting. Emit complete projections for each selected session and preserve timestamp, model, project, cache counters, subagents and fork deduplication.
- Use an opaque checkpoint scoped to a provider and configured store. More work must advance the cursor even when no eligible row was emitted. Start another bounded pass from an exhausted checkpoint. Never infer deletions from a page.
- Exercise cancellation, small limits, resume and direct-reader parity with fixtures. Verify the Fx group contains all three providers for all three ports, run the race suite and build.

## Limits of the first implementation

The file-backed adapters run bounded passes, not a filesystem change feed. During a pass their checkpoints can retain IDs or preferred locators to keep duplicate selection correct after restart; those sets are dropped on completion. Directory enumeration and point reads of a selected record's dependencies are separate from the candidate limit. Codex shares a stat-keyed cache of its optional title journal across catalog pages.

Do not treat a finished pass as a deletion feed. Physical deletion reconciliation belongs with the persistent index. Codex can explicitly withdraw a catalog row if it later finds the authoritative duplicate and the direct reader would hide it. Unresolved legacy fork usage does not replace the previous projection.
