package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

const inlineTranscript = "SELECT type,time_created,data,'','' FROM session_message WHERE session_id=? AND type IN ('user','assistant') ORDER BY seq"

const splitTranscript = `
	SELECT kind, stamp, body, part, call FROM (
		SELECT m.type AS kind, m.time_created AS stamp, m.data AS body, '' AS part, '' AS call,
			m.seq, 1 AS lane, 0 AS ordinal
		FROM session_message m
		WHERE m.session_id=?1 AND m.type IN ('user','assistant')
		UNION ALL
		SELECT 'part', p.time_created, p.data, p.type, coalesce(p.call_id,''), m.seq, 0, p.ordinal
		FROM session_part p JOIN session_message m ON m.id=p.message_id AND m.session_id=p.session_id
		WHERE p.session_id=?1 AND m.type='assistant'
	) ORDER BY seq,lane,ordinal`

const v1Transcript = `
	SELECT CASE json_extract(m.data,'$.role') WHEN 'user' THEN 'user-part' ELSE 'part' END,
		m.time_created,p.data,'',''
	FROM message m JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
	WHERE m.session_id=? AND CASE WHEN json_valid(m.data) THEN json_extract(m.data,'$.role') IN ('user','assistant') END
	ORDER BY m.time_created,m.id,p.id`

func walkTranscript(ctx context.Context, q querier, id, query string, visit func(entity.SessionEntry) bool) (int64, error) {
	rows, err := q.QueryContext(ctx, query, id)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var size int64
	for rows.Next() {
		var kind, partKind, callID string
		var stamp int64
		var body []byte
		if err := rows.Scan(&kind, &stamp, &body, &partKind, &callID); err != nil {
			return size, err
		}
		size += int64(len(body))
		at := millis(stamp)
		if kind == "part" || kind == "user-part" {
			role := "assistant"
			if kind == "user-part" {
				role = "user"
			}
			if !visitPartAsRole(body, partKind, callID, role, at, visit) {
				break
			}
			continue
		}
		var message struct {
			Text    string
			Content []json.RawMessage
		}
		if json.Unmarshal(body, &message) != nil {
			continue
		}
		if kind == "user" {
			if text := cleanPrompt(message.Text); text != "" &&
				!visit(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: "user", Text: text, Timestamp: at}) {
				break
			}
			continue
		}
		for _, part := range message.Content {
			if !visitPartAsRole(part, "", "", "assistant", at, visit) {
				return size, nil
			}
		}
	}
	return size, rows.Err()
}

func cleanPrompt(text string) string {
	return strings.TrimSpace(sessionfiles.StripLeadingContextBlocks(text, "system-reminder", "hook_result"))
}

func visitPartAsRole(raw []byte, kind, callID, role string, at time.Time, visit func(entity.SessionEntry) bool) bool {
	var part struct {
		Type, Text, ID, Name, Tool, CallID string
		Synthetic, Ignored                 bool
		State                              struct {
			Status  string
			Input   json.RawMessage
			Content json.RawMessage
			Output  json.RawMessage
			Error   json.RawMessage
		}
	}
	if json.Unmarshal(raw, &part) != nil || part.Synthetic || part.Ignored {
		return true
	}
	if kind == "" {
		kind = part.Type
	}
	switch kind {
	case "text":
		text := strings.TrimSpace(part.Text)
		if role == "user" {
			text = cleanPrompt(text)
		}
		if text != "" {
			return visit(entity.SessionEntry{Kind: entity.SessionEntryMessage, Role: role, Text: text, Timestamp: at})
		}
	case "tool":
		if role != "assistant" {
			return true
		}
		if callID == "" {
			callID = part.CallID
			if callID == "" {
				callID = part.ID
			}
		}
		name := part.Name
		if name == "" {
			name = part.Tool
		}
		if !visit(entity.SessionEntry{
			Kind: entity.SessionEntryToolCall, Role: "assistant", ToolName: name, CallID: callID,
			Text: jsonText(part.State.Input), Timestamp: at,
		}) {
			return false
		}
		var result string
		switch part.State.Status {
		case "completed":
			result = toolContent(part.State.Content)
			if result == "" {
				result = jsonText(part.State.Output)
			}
		case "error":
			result = jsonText(part.State.Error)
		}
		if result != "" {
			return visit(entity.SessionEntry{Kind: entity.SessionEntryToolResult, Role: "tool", CallID: callID, Text: result, Timestamp: at})
		}
	}
	return true
}

func v1PromptText(raw []byte) string {
	var text string
	visitPartAsRole(raw, "", "", "user", time.Time{}, func(entry entity.SessionEntry) bool {
		text = entry.Text
		return false
	})
	return text
}

func firstV1Title(ctx context.Context, q querier, id string) (string, error) {
	var title string
	_, err := walkTranscript(ctx, q, id, v1Transcript, func(entry entity.SessionEntry) bool {
		if entry.Role != "user" {
			return true
		}
		title = strings.Join(strings.Fields(entry.Text), " ")
		return false
	})
	return title, err
}

func jsonText(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) == nil {
		return compact.String()
	}
	return ""
}

func toolContent(raw json.RawMessage) string {
	var parts []struct{ Type, Text string }
	if json.Unmarshal(raw, &parts) != nil {
		return jsonText(raw)
	}
	var lines []string
	for _, part := range parts {
		if part.Type == "text" && part.Text != "" {
			lines = append(lines, part.Text)
		}
	}
	return strings.Join(lines, "\n")
}
