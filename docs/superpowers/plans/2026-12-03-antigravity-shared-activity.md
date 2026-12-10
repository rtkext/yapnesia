# Shared Antigravity quota activity

**Goal:** A prompt in either Antigravity Desktop or CLI can activate one Antigravity quota badge for the shared local account.

**Architecture:** Keep the two history adapters and the one native CLI quota reader. Register a quota activity adapter under the Antigravity brand; it takes the latest valid prompt timestamp across the configured catalogs in shared sign-in mode. Keep CLI-only activity when an explicit ADC, alternate Cloud project, or API-key configuration is detected. Do not inspect credentials.

- [x] Cover Desktop-only activity, newest-prompt selection, missing or malformed catalogs, and explicit non-shared authentication settings with synthetic fixtures.
- [x] Wire the single Antigravity activity and badge into the TUI and daemon, keeping `agy usage --json` as the only quota request.
- [x] Update README, run full race tests and build, and check the diff.
