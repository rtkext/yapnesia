# Historical session retrieval

Keep the existing SQLite cache and exact search semantics. A trigram projection reduces the number of compressed transcripts opened by confirmed search; it only proposes candidates. A query with no safe three-character literal uses the existing scan. Existing snapshots without the new projection and provider history not cached must still be searched. Build incrementally, preserve scope, transactionality, revisions, and deletion rules.

The separate `:related` command explores one hop from the selected session: explicit parent and children, then recent sessions with the same recorded working directory. Display the reason, keep search ordering unchanged, and do not invent edges from titles or similar-looking paths. No graph database.

History reads belong to application use cases, not the TUI. Keep context cancellation, stable scoped identity and bounded neighbor responses; these are suitable entry points for a future local MCP adapter for historical search. Do not start a server, send history to any service, or include snippets/credentials not required by the UI today.
