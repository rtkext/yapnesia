# Provider paths in `:config`

Use one scrollable settings window with a Session table section and one section for each provider. Arrow keys move between editable rows; Enter opens a centered editor. The editor saves on Enter and cancels on Esc. Show an editable binary path, a read-only detected version, and an editable history path. Blank fields mean auto: use PATH and known executable directories, and the same environment variables and history defaults as the existing adapters. Show the effective paths and distinguish `CLI not found`, invalid manual paths, and `Version unavailable`. Opening settings or pressing F5 checks provider versions in the background. Startup detection does not run provider binaries and history reads do not depend on them. Existing opt-in quota polling is unchanged.

Store only manual overrides in the existing TOML config under `[providers.<source>]`. Prefer explicit manual paths; do not fall back on their failure. If the config cannot be read, keep the UI available but do not assume the provider pointed at its default store. Preserve existing table settings and preview state. Accept absolute paths or `~/…`; a missing target may be saved and displayed as missing. For Codex and Kimi use the provider data root; for OpenCode allow its data directory or a SQLite file; Antigravity uses the catalog directory. Desktop Antigravity has no CLI and exposes only its history path.

Use the configured paths for index scopes, direct reads, and native actions where the provider can target the configured store. Do not call a destructive native action on a different store. Antigravity CLI cannot target a custom history root, so a custom root is read-only for native actions. Preserve the existing raw-format and provider-specific safety checks.

## Approaches

- **Chosen:** Snapshot settings when Fx starts. Saved paths display `restart required` when they differ from the startup settings. The current catalog and native operations retain their original scope until restart. This keeps indexing and native actions consistent without rebuilding the app.
- Hot reload would require stopping current reads and the index worker and replacing all affected provider dependencies together. It is not needed for this change.
