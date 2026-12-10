# OpenCode history parity

1. Cover V1 SQLite catalog, inspection, changed and unchanged previews, shared transcript filtering/search, and native resume. Select the storage dialect without changing V2 queries.
2. Cover V1 activity and rates with multi-step, cached and pending usage. Reuse the same V1 step selection as historical stats.
3. Implement bounded legacy JSON catalog, transcript, search, activity and usage. Test fallback, strict source precedence, and unsafe/invalid file handling.
4. Update README, run package regressions and full race suite/build, then smoke-test the installed V2 store read-only.

Work in the existing checkout. No branches, changes to other providers, commits, or remote operations on the repository.
