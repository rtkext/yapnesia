# OpenCode statistics implementation

1. Extend the CLI/Fx stats integration test with an isolated OpenCode v2 SQLite fixture. Reproduce the missing OpenCode entry.
2. Test the SQLite adapter at its public boundary for period and model attribution, compaction, cache accounting, fork copies and partial data. Implement `ReadTokenUsage` in `internal/infrastructure/opencode/token_usage.go` and register the port in `module.go`.
3. Document the additional provider in README. Run the focused tests, the full race suite and the build.
