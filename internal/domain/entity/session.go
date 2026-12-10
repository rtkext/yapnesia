package entity

import "time"

type SessionSource string

const (
	SessionSourceCodex          SessionSource = "codex"
	SessionSourceKimi           SessionSource = "kimi"
	SessionSourceOpenCode       SessionSource = "opencode"
	SessionSourceAntigravity    SessionSource = "antigravity"
	SessionSourceAntigravityCLI SessionSource = "antigravity-cli"
)

type SessionRef struct {
	Source SessionSource
	ID     string
}

type SessionMetadata struct {
	Ref        SessionRef
	ParentRef  SessionRef // Zero when the provider did not record an explicit parent.
	StartedAt  time.Time
	ModifiedAt time.Time
	CWD        string
	Model      string
	SizeBytes  int64
	Title      string
	IsSubagent bool
}

const (
	SessionEntryMessage    = "message"
	SessionEntryToolCall   = "tool_call"
	SessionEntryToolResult = "tool_result"
)

type SessionEntry struct {
	Kind      string
	Timestamp time.Time
	Role      string
	Text      string
	ToolName  string
	CallID    string
}

type SessionInspection struct {
	Metadata SessionMetadata
	Entries  []SessionEntry
	Revision string // Opaque to the caller; pass it back only for the same session.
}
