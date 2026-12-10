# Historical session retrieval implementation plan

**Spec:** [Historical session retrieval](../specs/2026-12-08-historical-retrieval-design.md)

- [x] Search: capture a mandatory literal in the existing LIKE compiler; create a conservative SQLite trigram prefilter over `transcript.MessageText`. Recheck hits with the existing matcher, use the old path for short patterns/missing projection, and maintain the projection on writes/removals/forget. Reuse a GZIP reader for the scan. Verify case/escape/wildcard parity and benchmark the 10k-candidate path.
- [x] Graph reads: add transport-free `Related` use-case method with scoped identities, a bounded one-hop SQLite query and regression coverage for ordering, scope, and false edges.
- [x] TUI: wire `:related` to the use case and reuse the picker and popup. Navigate to the selected neighbor without broadening exact search results; cover async cancellation and selection.
- [x] README: document what the two modes search and what remains for a future MCP adapter. Run the race suite, focused benchmarks, and the headless PTY check.

Validation: 515 Go race tests, POSIX PTY smoke, and a real-CLI related-session jump passed. The 10k selective search benchmark measured 187 ms and 49.1 MB/op for the exact scan, versus 25.6 ms and 2.23 MB/op for trigram candidates on Apple M3 Pro. No MCP transport was added.
