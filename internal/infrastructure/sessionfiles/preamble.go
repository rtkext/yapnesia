package sessionfiles

import (
	"strings"
	"unicode"
)

// StripLeadingContextBlocks removes only complete leading blocks named by the adapter.
// A provider may add attributes to the opening tag. Prompt text after a block is kept.
func StripLeadingContextBlocks(body string, tags ...string) string {
nextBlock:
	for {
		prefix := strings.TrimLeftFunc(body, unicode.IsSpace)
		for _, tag := range tags {
			open, ok := strings.CutPrefix(prefix, "<"+tag)
			if !ok || len(open) == 0 || !strings.ContainsRune("> \t\r\n", rune(open[0])) {
				continue
			}
			_, content, opened := strings.Cut(open, ">")
			if !opened {
				return body
			}
			_, tail, closed := strings.Cut(content, "</"+tag+">")
			if !closed {
				return body
			}
			body = strings.TrimLeft(tail, "\r\n")
			continue nextBlock
		}
		return body
	}
}
