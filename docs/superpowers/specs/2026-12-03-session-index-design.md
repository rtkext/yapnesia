# Provider-neutral session indexing

The index is derived data, not a session store. A provider identifies its backing store separately from its agent name. A session is addressed by `(source, store ID, native session ID)`. Paths, row IDs, provider offsets and SQLite are not domain concepts; a catalog row may hold an opaque locator that only its provider can resolve.

Use three typed projections rather than a single snapshot that forces every adapter to read everything:

- Catalog: existing normalized session metadata, locator and revision.
- Transcript: existing normalized session entries at one revision. Emitting this projection does not require persisting the full text or adding FTS.
- Token usage: per-session, timestamped normalized contributions with model and project attribution from the event, not from the session's current metadata. Skip copied history and emit deltas rather than cumulative snapshots.

A provider implements only the projections it can produce. Each projection has a separate opaque cursor per store. A batch replaces a projection for its listed sessions; an empty snapshot is different from not reporting a snapshot. Omitted sessions are untouched. Explicit deletes affect only that projection. The repository applies the batch and advances its cursor atomically, rejecting a batch if the previously read cursor no longer matches. A failed read or write does not advance it.

The batch limit bounds candidates examined, not just results emitted. The provider can return an empty batch with an advanced cursor when it encounters only unchanged items. A batch with changes or more work must advance.

This phase adds contracts only. Query shapes, discovery scheduling, Fx wiring, SQLite, FTS, and TUI behavior are outside this phase.
