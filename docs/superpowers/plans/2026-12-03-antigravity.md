# Antigravity App and CLI implementation plan

**Goal:** Read App and CLI sessions offline, expose a shared normalized preview/search, and resume main CLI sessions by exact ID.

**Architecture:** Two source scopes use one repository and parser. Read metadata from private snapshots of each native SQLite summaries database and WAL, and transcript steps from the matching local brain directory. Do not select a source by the summary row's store tag; App mirrors CLI rows.

- [x] Cover native summary metadata, mirrored IDs, missing/corrupt history, project URI validation, and refresh/search parity in synthetic fixtures.
- [x] Implement the shared repository, read-only catalog and lazy transcript inspection. Register App and CLI as separate Fx sources and brand both using the official mark.
- [x] Test and implement bounded catalog/transcript index pages with restartable, scope-bound cursors and no deletion from unproven absence.
- [x] Validate CLI resume through `ports.Cmd`, update README, smoke-read local stores without printing session content, and run tests/build with readonly modules.

**Out of scope:** Native GUI opening, legacy encrypted storage, quota, and token statistics. Token indexing requires confirmed attribution of forked history; do not make incomplete telemetry look authoritative.
