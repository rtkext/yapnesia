# Session search

## Interaction

- `/` opens a draft pattern in the existing command input. Typing reorders the catalog using already-loaded session titles and project names/paths. It never reads transcripts on a keystroke.
- Enter keeps the pattern active and starts a cancellable background scan of local transcripts. Esc while editing restores the previously accepted search. `:c` clears the pattern, cancels the scan, and restores activity order. An empty confirmed pattern also clears search.
- Matches sort ahead of nonmatches. For equal relevance, keep the catalog's activity order. Prefer a title match over a transcript match, and a transcript match over a project/path match.
- Keep the selected session by source and ID and do not reload its preview just because its rank changed. Show the top of the reordered list without auto-selecting a match. Keep session groups intact: a matching descendant raises its group and its ancestor path is revealed temporarily during search. Clearing search restores the normal folding state; explicitly selecting a revealed descendant keeps its path open so the selection stays visible.
- Ignore late work from superseded scans. If some transcripts cannot be read, keep available matches and show that the result is partial rather than silently treating every unread file as a nonmatch.

## Pattern syntax

- Plain input such as `/docker` matches a substring, case-insensitively. Patterns with explicit wildcards match the whole field: `%` matches zero or more characters, `_` matches one Unicode character. For example, `/%docker%build%` finds `docker` followed by `build` anywhere in one field. Backslash escapes `%`, `_`, and backslash itself.
- Apply the pattern independently to each title, project name/path, or user/assistant message. Do not match across message boundaries or include injected preambles and tool I/O. There is no `SELECT`, field-expression grammar, or Boolean evaluation in this version.

## Approaches and boundaries

Use the agreed `LIKE`-style patterns rather than SQL expressions with field names and Boolean operators. A local index like the reference would speed repeated transcript searches, but adds a storage and indexing lifecycle. Start with one streaming pass on Enter, without a new database or dependency; keep the fast metadata pass independent.

The TUI owns draft, committed pattern, and visible order. The application use case owns pattern matching and coordinates transcript lookup through a repository port. The Codex adapter reuses rollout discovery and decoding, resolves eligible rollouts once per scan, and reads only local files. The TUI reuses its existing input and keeps domain-specific state out of `pkg/tui`.
