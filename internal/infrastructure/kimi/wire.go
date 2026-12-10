package kimi

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"strings"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type part struct{ Type, Text string }
type wireRecord struct {
	Type    string
	Time    int64
	Message struct {
		Role       string
		Origin     json.RawMessage
		Content    json.RawMessage
		ToolCallID string `json:"toolCallId"`
	}
	Event struct {
		Type, Name, StepUUID, ToolCallID string
		Part                             part
		Args, Result                     json.RawMessage
	}
}

func partsText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []part
	_ = json.Unmarshal(raw, &parts)
	var result strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			result.WriteString(p.Text)
		case "image_url":
			result.WriteString("[image]")
		case "audio_url":
			result.WriteString("[audio]")
		case "video_url":
			result.WriteString("[video]")
		}
	}
	return result.String()
}
func withoutKimiPreamble(body string) string {
	return sessionfiles.StripLeadingContextBlocks(body, "hook_result", "system-reminder")
}

func wireEntry(line []byte) (entity.SessionEntry, string) {
	var record wireRecord
	if json.Unmarshal(line, &record) != nil {
		return entity.SessionEntry{}, ""
	}
	entry := entity.SessionEntry{Timestamp: kimiTime(record.Time)}
	switch record.Type {
	case "context.append_message":
		m := record.Message
		if m.Role == "user" {
			var origin struct{ Kind string }
			_ = json.Unmarshal(m.Origin, &origin)
			switch origin.Kind {
			case "injection", "system_trigger", "skill_activation", "task":
				return entry, ""
			}
		}
		entry.Text = partsText(m.Content)
		if m.Role == "user" {
			entry.Text = withoutKimiPreamble(entry.Text)
		}
		entry.Role = m.Role
		if (m.Role == "user" || m.Role == "assistant") && strings.TrimSpace(entry.Text) != "" {
			entry.Kind = entity.SessionEntryMessage
		} else if m.Role == "tool" {
			entry.Kind = entity.SessionEntryToolResult
			entry.CallID = m.ToolCallID
		}
	case "context.append_loop_event":
		e := record.Event
		switch e.Type {
		case "content.part":
			if e.Part.Type == "text" && e.Part.Text != "" {
				entry.Kind = entity.SessionEntryMessage
				entry.Role = "assistant"
				entry.Text = e.Part.Text
				return entry, e.StepUUID
			}
		case "tool.call":
			entry.Kind = entity.SessionEntryToolCall
			entry.CallID = e.ToolCallID
			entry.ToolName = e.Name
			entry.Text = string(e.Args)
		case "tool.result":
			entry.Kind = entity.SessionEntryToolResult
			entry.CallID = e.ToolCallID
			var result struct{ Output string }
			if json.Unmarshal(e.Result, &result) == nil {
				entry.Text = result.Output
			} else {
				_ = json.Unmarshal(e.Result, &entry.Text)
			}
		}
	}
	return entry, ""
}

func readWire(ctx context.Context, root *os.Root, path string, visit func(entity.SessionEntry) bool) (fs.FileInfo, error) {
	var pending entity.SessionEntry
	var step string
	var content strings.Builder
	flush := func() bool {
		if step == "" {
			return true
		}
		pending.Text = content.String()
		step = ""
		content.Reset()
		return visit(pending)
	}
	stopped := false
	info, err := sessionfiles.ReadLines(ctx, root, path, func(line []byte, _ bool) (bool, error) {
		e, id := wireEntry(line)
		if e.Kind == "" {
			return true, nil
		}
		if id != step || id == "" {
			if !flush() {
				stopped = true
				return false, nil
			}
		}
		if id == "" {
			stopped = !visit(e)
			return !stopped, nil
		}
		pending, step = e, id
		content.WriteString(e.Text)
		return true, nil
	})
	if err == nil && !stopped {
		flush()
	}
	return info, err
}
