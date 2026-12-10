package transcript

import (
	"strings"

	"yapnesia/internal/domain/entity"
)

// MessageText returns visible text from an already normalized transcript entry.
func MessageText(entry entity.SessionEntry) (string, bool) {
	if entry.Kind != entity.SessionEntryMessage || (entry.Role != "user" && entry.Role != "assistant") {
		return "", false
	}
	return entry.Text, strings.TrimSpace(entry.Text) != ""
}
