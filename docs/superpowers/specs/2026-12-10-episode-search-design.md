# Episode search: local first version

Find a past task and jump to the exact request, answer, code block, or tool record that explains why it matched. The ranked result is an episode, not a session or an individual message. Keep `/` and its SQL-LIKE semantics unchanged.

## Approaches

- **Local rules over normalized transcripts (chosen).** Repeatable, offline, incremental; ambiguous topic changes can stay grouped. Use this version to establish the ranking and navigation baseline.
- **Model-assisted episode boundaries and summaries (deferred).** Potentially better on implicit topic changes, but adds local resource use or a privacy decision and needs labeled boundaries to show a gain. Revisit only after the local version works. An embedding model for retrieval is independent of this choice.

## Hierarchy and evidence

Keep the existing catalog as the session level. Its identity is `(source, store, native session ID)`. Under it, store a derived episode projection of the normalized transcript:

| Level | Owns | Direct parent |
|---|---|---|
| Episode | An ordered group of turns on one task, with status `open` or `completed` | Session |
| Turn | A human request and subsequent agent/tool entries up to the next human request | Episode |
| Chunk | A text or fenced-code span, a tool call, or a tool result | Turn |

Store order and original provenance independently of display order. Evidence carries the scoped session identity, transcript revision, episode, turn, entry ordinal, and UTF-8 byte range within the normalized entry text. Tool metadata without a text span can link to the entry itself. Ranges must resolve against that revision only. Treat episode and chunk IDs as revision-local; do not jump to the same ordinal in a newer revision as a fallback.

Derive from the same normalized entries used by inspection; never reread providers or infer relationships across sessions. System and injected content excluded by the provider stays excluded. Keep leading visible agent material in an unprompted turn rather than inventing a user request. Keep tool calls and results at their observed positions; correlate using a recorded call ID when available. Evidence is literal history, not proof that the agent's claims were true.

## Deterministic boundaries

1. Split turns at visible human requests. Keep replies, clarifications, and retries about the current goal in the same episode, even across several turns.
2. A clearly marked new task starts a new episode. A new task does not prove that the previous one completed. Look for conservative English/Russian markers in the top-level dialogue, not inside quoted material, code, or tool output.
3. Use explicit completion in the dialogue as evidence to mark an episode completed. A request to continue or fix the same work reopens it. After completion, a clearly independent request starts a new episode; keep ambiguous requests attached. Neither elapsed time, the end of the file, nor an assistant response by itself is completion evidence.

For example, “добавь дату” → “а формат произвольный?” → “да, готово” belongs together. “Отдельная задача: добавь поиск по истории” starts the next episode. “Формат всё ещё сбрасывается” after the first completion reopens the date episode if it is the current task; the first version does not move turns backward across an intervening task. Keep the rule set small and test the uncertain cases where the fallback is to keep turns together.

## Search and representations

Keep one episode identity across its representations. Use extracts, not generated summaries, in the first version:

- `Intent`: human text that begins the task. `Summary`: an explicit outcome statement, when present. `Impl`: selected implementation descriptions or code excerpts, when present.
- `Symbols` and `Files`: identifiers and paths actually observed in code, links, or normalized tool metadata. Do not invent references or open mentioned files.
- `Original`: all visible human/assistant prose and code is searchable, including middle turns absent from the extracts. Split oversized text into bounded chunks. Address each by its evidence span and fetch snippets from the normalized transcript rather than storing a second full transcript. For typed tool chunks, index tool names and supported structured references, not arbitrary arguments or raw output.

Use SQLite FTS5 with BM25 for lexical candidates and exact file/symbol lookups for structural candidates. Treat the whole query as a structural candidate and also look for path-shaped tokens and backtick-delimited references in natural-language queries. No fuzzy symbol matching or new query DSL is required. Restrict both channels to configured scopes. Group candidates by episode **within each channel** before rank fusion: use the best rank from that channel, not the number of matching chunks or representations. Fuse the lists with RRF, retain the matched source spans, break ties deterministically, and deduplicate overlapping evidence. Load only bounded context around the best evidence for the final results. The first version does not require a separate neural reranker.

Expose a ranked-episode use case with repository ports; keep SQL in `internal/infrastructure/sessionindex` and transcript rules in the application. Open an editable workspace with `:search`; Enter submits the query. Group ranked episodes by scoped session, reuse the catalog's provider styles and activity time format, and preview the matching episodes below the list. Enter from the list or preview opens the entire scoped session at the matching chunk, including a chunk late in a long turn. Report stale or unavailable evidence rather than showing a different fragment. Do not couple the query contract to Bubble Tea; a future MCP adapter can reuse the use case.

## Index lifecycle

Use a rebuildable projection in the existing private SQLite cache. Build in bounded, cancellable background work from current cached transcripts; no full reindex before showing the TUI and no external network. Include the projection format version and transcript revision. Publish one session's hierarchy and search rows atomically only if its source revision still matches. Invalidate outdated rows on replacement or confirmed deletion, including FTS rows; a partial provider page is not a deletion. Failed projection work is retryable without changing provider checkpoints or serving mismatched evidence. Label searches as covering indexed history and report pending projections; provider sync progress or unavailability is a separate status where known. Fully projected cached rows do not imply that all provider history has been read.

Seed legacy caches with a saved keyset cursor. Transcript writes enqueue replacements by scoped ID, so normal backfill polls don't scan the history. A damaged cached payload stays pending but is not retried until that transcript is rewritten; it doesn't hold up other sessions.

## Acceptance and follow-up

- Exercise multi-turn tasks, explicit switches before completion, same-task follow-ups after completion, empty or interrupted history, and misleading text in code and tool records.
- With a real temporary SQLite cache, prove exact symbol/path and lexical queries return the right episode **and original span**, including an answer found only in a middle turn and two stores that reuse a native session ID. Cover a long episode with duplicate hits, revision replacement, deletion, partial backfill, and cancellation. Verify that `/` still behaves as before.
- Establish the lexical-plus-structural baseline on synthetic bilingual tasks labeled by episode and evidence. Record episode and evidence hit rates separately, plus indexing time, query latency, peak RSS, and database size.
- Then compare the same baseline augmented by one dense model at a time: Bekko 64d/128d, multilingual-e5-base, BGE-M3, and Qwen3-Embedding-0.6B. Runs stay opt-in and offline after setup. No production model dependency, model segmentation, generated summaries, or MCP server in this phase.
