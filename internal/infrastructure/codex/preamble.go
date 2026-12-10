package codex

import (
	"strings"
	"unicode"

	"yapnesia/internal/infrastructure/sessionfiles"
)

func withoutCodexPreamble(body string) string {
	for {
		prefix := strings.TrimLeftFunc(body, unicode.IsSpace)
		heading, after, _ := strings.Cut(prefix, "\n")
		heading = strings.TrimSpace(heading)
		if heading == "# AGENTS.md instructions" || strings.HasPrefix(heading, "# AGENTS.md instructions for ") {
			prefix = strings.TrimLeftFunc(after, unicode.IsSpace)
			if !strings.HasPrefix(prefix, "<INSTRUCTIONS>") {
				return body
			}
		}
		clean := sessionfiles.StripLeadingContextBlocks(prefix, "INSTRUCTIONS", "environment_context", "user_instructions", "app-context",
			"permissions instructions", "skills_instructions", "apps_instructions", "plugins_instructions", "collaboration_mode")
		if clean == prefix {
			return body
		}
		body = clean
	}
}
