# Full OpenCode history support

Use the existing OpenCode ports for V2 SQLite, V1 SQLite and the legacy JSON store. Select one source: V2 wins over V1 in a mixed database, and legacy JSON is a fallback only for the default data directory when no SQLite file exists. An explicit `OPENCODE_DB` is never replaced by another store. Do not start OpenCode to read or identify its data, and do not read credentials or migrate the store.

Normalize V1 messages and parts into the same message and tool entries used by V2. Preview and search use one decoder. The catalog retains project paths and recorded parent relationships. Synthetic and ignored parts do not become prompts. Use read-only, cancellable SQLite queries and bounded, root-confined reads for JSON.

Support history statistics, activity and recent rates for each format. Count each V1 step once, use message totals only as a fallback, and exclude cached reads from recent rates. Preserve unknown versus measured zero.

Resume is an explicit user action using the native `--session` argument. Only the V2 command uses the service-isolation flag. Preserve the selected store and project directory in the command; launching a compatible version of OpenCode remains the user's responsibility.
