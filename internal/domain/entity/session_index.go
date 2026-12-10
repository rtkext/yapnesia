package entity

import "time"

// SessionIndexScope identifies a provider's backing store. Native session IDs
// are unique within a scope, not across profiles or archives.
type SessionIndexScope struct {
	Source  SessionSource
	StoreID string // Stable, opaque, and not a credential.
}

// SessionIndexProjection identifies an independently synchronized stream.
type SessionIndexProjection string

const (
	SessionIndexCatalog    SessionIndexProjection = "catalog"
	SessionIndexTranscript SessionIndexProjection = "transcript"
	SessionIndexTokenUsage SessionIndexProjection = "token_usage"
)

// SessionIndexCursor is an adapter-owned checkpoint for one scope and projection.
// The zero value starts the scan. Consumers must not parse or order cursors.
type SessionIndexCursor string

// IndexedSession is the catalog projection. The locator is only interpreted by
// the originating provider; it can change when a session moves to an archive.
type IndexedSession struct {
	Metadata SessionMetadata
	Locator  string
	Revision string
}

// IndexedTranscript contains normalized entries at one source revision.
type IndexedTranscript struct {
	Ref      SessionRef
	Revision string
	Entries  []SessionEntry
}

// TokenUsageEvent is a normalized usage contribution, not a cumulative counter.
// Model and Project describe the event rather than the session's current state.
type TokenUsageEvent struct {
	At      time.Time
	Model   string
	Project string
	Usage   TokenUsage
}

// IndexedTokenUsage contains a session's deduplicated usage at one revision.
type IndexedTokenUsage struct {
	Ref      SessionRef
	Revision string
	Events   []TokenUsageEvent
}

// SessionIndexBatch contains changes to one projection in one store. Each
// upsert replaces that session's projection, including an empty snapshot.
// Omitted sessions are untouched, and removals affect this projection only.
// A ref belongs to the source of the scope and appears at most once per batch.
type SessionIndexBatch[T any] struct {
	Upserts    []T
	Removed    []SessionRef
	NextCursor SessionIndexCursor
	HasMore    bool // More work in this pass; false does not imply other streams are complete.
}
