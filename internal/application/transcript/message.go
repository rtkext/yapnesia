package transcript

import (
	"strings"
	"unicode"

	"ass/internal/domain/entity"
)

// MessageText returns the human or agent text shown in the session preview.
func MessageText(entry entity.SessionEntry) (string, bool) {
	if entry.Kind != entity.SessionEntryMessage {
		return "", false
	}
	text := entry.Text
	switch entry.Role {
	case "user":
		text = withoutCodexPreamble(text)
	case "assistant":
	default:
		return "", false
	}
	return text, strings.TrimSpace(text) != ""
}

func withoutCodexPreamble(body string) string {
	tags := [...]string{"INSTRUCTIONS", "environment_context", "user_instructions", "app-context",
		"permissions instructions", "skills_instructions", "apps_instructions", "plugins_instructions", "collaboration_mode"}

nextBlock:
	for {
		prefix := strings.TrimLeftFunc(body, unicode.IsSpace)
		heading, afterHeading, _ := strings.Cut(prefix, "\n")
		heading = strings.TrimSpace(heading)
		if heading == "# AGENTS.md instructions" || strings.HasPrefix(heading, "# AGENTS.md instructions for ") {
			prefix = strings.TrimLeftFunc(afterHeading, unicode.IsSpace)
			if !strings.HasPrefix(prefix, "<INSTRUCTIONS>") {
				return body
			}
		}
		for _, tag := range tags {
			content, ok := strings.CutPrefix(prefix, "<"+tag+">")
			if !ok {
				continue
			}
			if _, tail, closed := strings.Cut(content, "</"+tag+">"); closed {
				body = strings.TrimLeft(tail, "\r\n")
				continue nextBlock
			}
			break
		}
		return body
	}
}
