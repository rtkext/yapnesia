package entity

import "time"

type EpisodeKind string

const (
	EpisodeText       EpisodeKind = "text"
	EpisodeCode       EpisodeKind = "code"
	EpisodeToolCall   EpisodeKind = "tool_call"
	EpisodeToolResult EpisodeKind = "tool_result"
)

type EpisodeSpan struct {
	Entry, Start, End int // Entry ordinal and UTF-8 byte range; zero-length for tool metadata.
	Kind              EpisodeKind
	Role, CallID      string
}

type EpisodeView uint8

const (
	EpisodeIntent EpisodeView = 1 << iota
	EpisodeSummary
	EpisodeImpl
)

type EpisodeReferenceKind string

const (
	EpisodeFile   EpisodeReferenceKind = "file"
	EpisodeSymbol EpisodeReferenceKind = "symbol"
)

type EpisodeReference struct {
	Kind  EpisodeReferenceKind
	Value string
}

type EpisodeChunk struct {
	Span       EpisodeSpan
	Text       string // Index input, not a second stored copy of the source.
	Views      EpisodeView
	References []EpisodeReference
}

type EpisodeTurn struct{ Chunks []EpisodeChunk }

type Episode struct {
	Intent    string
	Completed bool
	Turns     []EpisodeTurn
}

type EpisodeAnchor struct {
	Scope         SessionIndexScope
	SessionID     string
	Revision      string
	Episode, Turn int
	Span          EpisodeSpan
}

type EpisodeHit struct {
	Anchor                        EpisodeAnchor
	OtherEvidence                 []EpisodeAnchor // Other nonoverlapping matches from candidate channels.
	Intent, SessionTitle, Snippet string
	Completed                     bool
	Activity                      time.Time
	FirstEntry, LastEntry         int // Inclusive normalized transcript range of the episode.
}

type EpisodeCandidateLists struct {
	Lexical, Structural []EpisodeHit
	Pending             bool
}

type EpisodeSearchResult struct {
	Hits             []EpisodeHit
	Pending          bool // Cached transcripts are awaiting projection.
	ProvidersSyncing bool // Configured transcript history may not yet be present in cache.
}
