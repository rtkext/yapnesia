package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"yapnesia/internal/domain/entity"
)

type rolloutRecord struct {
	Type       string
	Timestamp  string
	Payload    json.RawMessage
	Provenance json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
}

func decodeRecord(line []byte, terminated bool) (rolloutRecord, bool, error) {
	line = bytes.TrimSpace(line)
	var record rolloutRecord
	if len(line) == 0 {
		return record, false, nil
	}
	if err := json.Unmarshal(line, &record); err != nil {
		// Codex can be observed in the middle of appending the last record.
		if !terminated {
			var raw json.RawMessage
			if errors.Is(json.NewDecoder(bytes.NewReader(line)).Decode(&raw), io.ErrUnexpectedEOF) {
				return record, false, nil
			}
		}
		return record, false, err
	}
	if record.Type == "" {
		return record, false, errors.New("missing rollout record type")
	}
	return record, true, nil
}

func decodePayload(record rolloutRecord, dest any) error {
	if err := json.Unmarshal(record.Payload, dest); err != nil {
		return fmt.Errorf("%s payload: %w", record.Type, err)
	}
	return nil
}

func (r rolloutRecord) metadata() (entity.SessionMetadata, error) {
	if r.Type != "session_meta" {
		return entity.SessionMetadata{}, fmt.Errorf("expected session_meta, got %q", r.Type)
	}
	var payload struct {
		ID           string
		SessionID    string `json:"session_id"`
		Timestamp    string
		CWD          string
		Model        string
		Source       json.RawMessage
		ThreadSource json.RawMessage `json:"thread_source"`
		ParentThread json.RawMessage `json:"parent_thread_id"`
	}
	if err := decodePayload(r, &payload); err != nil {
		return entity.SessionMetadata{}, err
	}
	if payload.ID == "" {
		payload.ID = payload.SessionID
	}
	if payload.ID == "" {
		return entity.SessionMetadata{}, errors.New("missing session ID")
	}
	started := timestamp(payload.Timestamp)
	if started.IsZero() {
		started = timestamp(r.Timestamp)
	}
	isSubagent, parentID := subagentParent(payload.Source, payload.ThreadSource)
	if isSubagent && parentID == "" && len(payload.ParentThread) != 0 {
		_ = json.Unmarshal(payload.ParentThread, &parentID)
	}
	var parentRef entity.SessionRef
	if parentID != "" && parentID != payload.ID {
		parentRef = entity.SessionRef{Source: entity.SessionSourceCodex, ID: parentID}
	}
	return entity.SessionMetadata{
		Ref:        entity.SessionRef{Source: entity.SessionSourceCodex, ID: payload.ID},
		ParentRef:  parentRef,
		StartedAt:  started,
		CWD:        payload.CWD,
		Model:      payload.Model,
		IsSubagent: isSubagent,
	}, nil
}

func subagentParent(source, threadSource json.RawMessage) (isSubagent bool, parentID string) {
	for _, raw := range []json.RawMessage{source, threadSource} {
		if string(raw) == `"subagent"` {
			isSubagent = true
			continue
		}
		if len(raw) > 0 && raw[0] == '{' {
			var source struct{ Subagent json.RawMessage }
			if json.Unmarshal(raw, &source) == nil && len(source.Subagent) > 0 && string(source.Subagent) != "null" {
				isSubagent = true
				if source.Subagent[0] == '{' {
					var subagent struct {
						ThreadSpawn struct {
							ParentID string `json:"parent_thread_id"`
						} `json:"thread_spawn"`
					}
					if json.Unmarshal(source.Subagent, &subagent) == nil && subagent.ThreadSpawn.ParentID != "" {
						return true, subagent.ThreadSpawn.ParentID
					}
				}
			}
		}
	}
	return isSubagent, ""
}

func (r rolloutRecord) entry() (entity.SessionEntry, bool, error) {
	var item struct {
		Type       string
		Role       string
		Name       string
		CallID     string `json:"call_id"`
		Arguments  json.RawMessage
		Input      json.RawMessage
		Output     json.RawMessage
		Content    json.RawMessage
		Provenance json.RawMessage `json:"internal_chat_message_metadata_passthrough"`
	}
	if err := decodePayload(r, &item); err != nil {
		return entity.SessionEntry{}, false, err
	}
	if item.Type == "" {
		return entity.SessionEntry{}, false, errors.New("missing response_item type")
	}
	entry := entity.SessionEntry{Timestamp: timestamp(r.Timestamp)}
	switch item.Type {
	case "message":
		if item.Role != "user" && item.Role != "assistant" {
			return entry, false, nil
		}
		var parts []activityPart
		if len(item.Content) != 0 {
			if err := json.Unmarshal(item.Content, &parts); err != nil {
				return entity.SessionEntry{}, false, fmt.Errorf("message content: %w", err)
			}
		}
		var text []string
		var kinds []string
		if item.Role == "user" {
			for _, raw := range []json.RawMessage{item.Provenance, r.Provenance} {
				var provenance *messageProvenance
				if len(raw) != 0 && json.Unmarshal(raw, &provenance) == nil && provenance != nil {
					kinds, _ = contentKinds(provenance, len(parts))
					break
				}
			}
		}
		typed := len(kinds) > 0
		if typed {
			text = typedParts(parts, kinds)
		} else {
			for _, part := range parts {
				if body, ok := part.text(); ok && body != "" {
					text = append(text, body)
				}
			}
		}
		body := strings.Join(text, "\n")
		if item.Role == "user" && !typed {
			body = withoutCodexPreamble(body)
		}
		if strings.TrimSpace(body) == "" {
			return entry, false, nil
		}
		entry.Kind, entry.Role, entry.Text = entity.SessionEntryMessage, item.Role, body
	case "function_call", "custom_tool_call":
		input := item.Arguments
		if item.Type == "custom_tool_call" {
			input = item.Input
		}
		entry.Kind, entry.ToolName, entry.CallID, entry.Text = entity.SessionEntryToolCall, item.Name, item.CallID, payloadText(input)
	case "function_call_output", "custom_tool_call_output":
		entry.Kind, entry.CallID, entry.Text = entity.SessionEntryToolResult, item.CallID, payloadText(item.Output)
	default:
		return entity.SessionEntry{}, false, nil
	}
	return entry, true, nil
}

func payloadText(raw json.RawMessage) string {
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			return text
		}
	}
	return string(raw)
}

func timestamp(raw string) time.Time {
	value, _ := time.Parse(time.RFC3339Nano, raw)
	return value
}
