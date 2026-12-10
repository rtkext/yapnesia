package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type transcriptInfo struct {
	StartedAt, ModifiedAt time.Time
	Model                 string
	FileInfo              fs.FileInfo
	IncompleteTail        bool
}

type transcriptRecord struct {
	Type, Source, Content, Model string
	CreatedAt                    string `json:"created_at"`
	ToolCalls                    []struct {
		Name string
		Args json.RawMessage
	} `json:"tool_calls"`
}

func decodeLine(line []byte, terminated bool, visit func(transcriptRecord) bool) (bool, error) {
	if len(bytes.TrimSpace(line)) == 0 {
		return true, nil
	}
	var record transcriptRecord
	if err := json.Unmarshal(line, &record); err != nil {
		if !terminated && errors.Is(json.NewDecoder(bytes.NewReader(line)).Decode(&json.RawMessage{}), io.ErrUnexpectedEOF) {
			return false, io.ErrUnexpectedEOF
		}
		return false, err
	}
	return visit(record), nil
}

func (r transcriptRecord) user() bool {
	return r.Type == "USER_INPUT" && (r.Source == "USER_EXPLICIT" || r.Source == "")
}

var modelSelection = regexp.MustCompile("(?m)`Model Selection`\\s+from\\s+.+?\\s+to\\s+(.+?)(?:\\.(?:\\s|$)|$)")

func cleanPrompt(body string) string {
	prompt, _ := promptParts(body)
	return prompt
}

func promptParts(body string) (prompt, settings string) {
	body = strings.TrimSpace(body)
	if rest, ok := strings.CutPrefix(body, "<USER_REQUEST>"); ok {
		for {
			if request, ok := strings.CutSuffix(rest, "</USER_REQUEST>"); ok {
				return strings.TrimSpace(request), settings
			}
			if prefix, _ := cutTrailingBlock(rest, "ADDITIONAL_METADATA"); prefix != rest {
				rest = prefix
			} else if prefix, modelSettings := cutTrailingBlock(rest, "USER_SETTINGS_CHANGE"); prefix != rest {
				if settings == "" {
					settings = modelSettings
				}
				rest = prefix
			} else {
				break
			}
		}
	}
	return strings.TrimSpace(sessionfiles.StripLeadingContextBlocks(body, "ADDITIONAL_METADATA", "USER_SETTINGS_CHANGE")), ""
}

func cutTrailingBlock(body, tag string) (rest, content string) {
	open := "<" + tag + ">"
	if before, ok := strings.CutSuffix(body, "</"+tag+">"); ok {
		if start := strings.LastIndex(before, open); start >= 0 {
			return strings.TrimSpace(before[:start]), before[start+len(open):]
		}
	}
	return body, ""
}

func firstUserTitle(ctx context.Context, root *os.Root, path string) (string, error) {
	var title string
	_, err := sessionfiles.ReadPrefixLines(ctx, root, path, 128<<10, func(line []byte, terminated bool) (bool, error) {
		return decodeLine(line, terminated, func(record transcriptRecord) bool {
			if record.user() {
				title, _, _ = strings.Cut(cleanPrompt(record.Content), "\n")
				title = strings.TrimSpace(title)
			}
			return title == ""
		})
	})
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil // The title budget can end inside a record.
	}
	return title, err
}

func readTranscript(ctx context.Context, root *os.Root, path string, visit func(entity.SessionEntry) bool) (transcriptInfo, error) {
	var info transcriptInfo
	type callRef struct{ name, id string }
	var pending []callRef
	callCount := 0
	consume := func(record transcriptRecord) bool {
		ts, _ := time.Parse(time.RFC3339Nano, record.CreatedAt)
		if !ts.IsZero() {
			if info.StartedAt.IsZero() || ts.Before(info.StartedAt) {
				info.StartedAt = ts
			}
			if ts.After(info.ModifiedAt) {
				info.ModifiedAt = ts
			}
		}
		emit := func(kind, role, text string, call callRef) bool {
			return visit == nil || visit(entity.SessionEntry{
				Kind: kind, Role: role, Text: text, Timestamp: ts, ToolName: call.name, CallID: call.id,
			})
		}
		switch {
		case record.user():
			pending = pending[:0]
			prompt, settings := promptParts(record.Content)
			if match := modelSelection.FindStringSubmatch(settings); len(match) > 1 {
				info.Model = strings.TrimSpace(match[1])
			}
			return prompt == "" || emit(entity.SessionEntryMessage, "user", prompt, callRef{})
		case record.Source != "" && record.Source != "MODEL":
			return true
		case record.Type == "PLANNER_RESPONSE":
			pending = pending[:0]
			if model := strings.TrimSpace(record.Model); model != "" {
				info.Model = model
			}
			if strings.TrimSpace(record.Content) != "" && !emit(entity.SessionEntryMessage, "assistant", record.Content, callRef{}) {
				return false
			}
			for _, tool := range record.ToolCalls {
				if tool.Name == "" {
					continue
				}
				callCount++
				call := callRef{tool.Name, strconv.Itoa(callCount)}
				pending = append(pending, call)
				if !emit(entity.SessionEntryToolCall, "assistant", string(tool.Args), call) {
					return false
				}
			}
		case isToolResult(record):
			var call callRef
			if len(pending) > 0 {
				call, pending = pending[0], pending[1:]
			} else if record.Type != "GENERIC" {
				call.name = strings.ToLower(record.Type)
			}
			return strings.TrimSpace(record.Content) == "" || emit(entity.SessionEntryToolResult, "tool", record.Content, call)
		}
		return true
	}
	fileInfo, err := sessionfiles.ReadAvailableLines(ctx, root, path, func(line []byte, terminated bool) (bool, error) {
		keepReading, err := decodeLine(line, terminated, consume)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			info.IncompleteTail = true
			return false, nil
		}
		return keepReading, err
	})
	info.FileInfo = fileInfo
	return info, err
}

func isToolResult(record transcriptRecord) bool {
	switch record.Type {
	case "GENERIC":
		return record.Source == "MODEL"
	case "RUN_COMMAND", "VIEW_FILE", "LIST_DIRECTORY", "CODE_ACTION", "SEARCH_WEB", "GREP_SEARCH":
		return true
	default:
		return false
	}
}
