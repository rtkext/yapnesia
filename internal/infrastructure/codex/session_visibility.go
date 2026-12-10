package codex

import (
	"bytes"
	"cmp"
	"encoding/json"
	"strings"
)

type messageProvenance struct {
	ItemKinds []string `json:"content_item_kinds"`
}

type activityPart struct {
	Type, Text  string
	Value, Data json.RawMessage
}

func (part activityPart) text() (string, bool) {
	switch part.Type {
	case "", "text", "input_text", "output_text":
		if part.Text != "" {
			return part.Text, true
		}
		for _, raw := range []json.RawMessage{part.Value, part.Data} {
			var text string
			if len(raw) != 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil && text != "" {
				return text, true
			}
		}
		return "", true
	default:
		return "", false
	}
}

type activityRecord struct {
	Type, Timestamp string
	Payload         struct {
		Type, Role, Message, Name string
		Images                    []json.RawMessage
		LocalImages               []json.RawMessage `json:"local_images"`
		Content                   []activityPart
		Provenance                *messageProvenance `json:"internal_chat_message_metadata_passthrough"`
	}
	Provenance *messageProvenance `json:"internal_chat_message_metadata_passthrough"`
}

func sampleActivity(line []byte) (timestamp string, housekeeping bool) {
	var record activityRecord
	err := json.Unmarshal(line, &record)
	if record.Type == "" {
		return "", len(bytes.TrimSpace(line)) == 0
	}
	return record.Timestamp, err == nil && record.isHousekeeping()
}

// Unknown or malformed events are not proof that a session is housekeeping-only.
func (record activityRecord) isHousekeeping() bool {
	item := record.Payload
	switch record.Type {
	case "session_meta", "turn_context", "meta":
		return true
	case "event_msg":
		switch item.Type {
		case "token_count", "task_started", "task_complete", "turn_started", "turn_completed", "turn_aborted":
			return true
		case "user_message":
			return len(item.Images) == 0 && len(item.LocalImages) == 0 && housekeepingText(item.Message)
		}
		return false
	case "response_item":
	default:
		return false
	}
	if item.Type != "message" {
		return false
	}
	switch item.Role {
	case "developer", "system":
		return true
	case "user":
	default:
		return false
	}
	kinds, valid := record.contentKinds()
	return valid && record.housekeepingUser(kinds)
}

func (record activityRecord) contentKinds() ([]string, bool) {
	return contentKinds(cmp.Or(record.Payload.Provenance, record.Provenance), len(record.Payload.Content))
}

func contentKinds(provenance *messageProvenance, partCount int) ([]string, bool) {
	if provenance == nil || len(provenance.ItemKinds) == 0 {
		return nil, true
	}
	kinds := provenance.ItemKinds
	if len(kinds) != partCount {
		return nil, false
	}
	for _, k := range kinds {
		if contentKind(k) == "" {
			return nil, false
		}
	}
	return kinds, true
}

func contentKind(raw string) string {
	kind, _, _ := strings.Cut(raw, " | ")
	return strings.TrimSpace(kind)
}

func typedParts(content []activityPart, kinds []string) []string {
	var parts []string
	for i, part := range content {
		if text, ok := part.text(); ok && strings.HasPrefix(contentKind(kinds[i]), "user.") && strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	return parts
}

func (record activityRecord) housekeepingUser(kinds []string) bool {
	for i, part := range record.Payload.Content {
		text, isText := part.text()
		if !isText {
			return false // Attachments are also user input.
		}
		if len(kinds) != 0 {
			kind := contentKind(kinds[i])
			if strings.HasPrefix(kind, "user.") && (kind != "user.text" || strings.TrimSpace(text) != "") {
				return false
			}
		} else if !housekeepingText(text) {
			return false
		}
	}
	return true
}

func housekeepingText(text string) bool {
	text = stripTitleContext(text)
	return text == "" || titleScaffoldHeading.MatchString(text) && !titleRequestHeading.MatchString(text)
}
