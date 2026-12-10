# Antigravity CLI quota implementation plan

**Goal:** Read Antigravity CLI account quotas and show them in `:quota`, the TUI status widget, and the macOS notch widget. Antigravity Desktop stays unchanged.

**Architecture:** A separate `ports.QuotaRepository` calls the native `agy usage --json` with bounded output and a timeout. The quota snapshot keeps model groups with their own buckets, while the compact views show the tightest known window. Background polling is driven by recent native CLI prompt timestamps, not quota responses.

- [x] Add fixture tests and implement quota decoding, CLI prompt activity, and named Fx bindings.
- [x] Add grouped windows to the domain and TUI, with scrollable details and activity-gated compact quota.
- [x] Register Antigravity CLI in the macOS notch daemon and forward all grouped rows without clipping to the old three-window limit.
- [x] Update README, run full race tests and build, and check the diff. Verify the configured CLI reader with a live quota-only query, without model turns or credential scraping.
