# OpenCode SQLite schema detection and V1 stats

1. Exercise both schemas through the public history reader with synthetic SQLite files. Test V1 multi-step usage, fallback, period boundaries, migrated timestamps, fork copies and V2 precedence when both schemas are present.
2. Move the read-only SQLite opener and format check into `storage.go`. Keep V2-only callers unchanged. Select the historical query by schema; share accumulation and error handling between the two paths.
3. Update README and run targeted tests, full race tests and the build. Smoke-test the available local V2 database without reading credentials or transcript bodies.
