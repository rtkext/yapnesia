package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"
	"yapnesia/internal/infrastructure/sessionfiles"
)

// shortcut: descriptions past 128 KiB are skipped; use indexed titles if this is common.
const titleReadBudget = 128 << 10

// shortcut: a tail record larger than this can hide recent timestamps; use indexed activity if this is common.
const activityTailBudget = 256 << 10

func threadNames(ctx context.Context, root *os.Root) map[string]string {
	names, _, err := readThreadNames(ctx, root)
	if err != nil {
		clear(names) // The index is optional; fall back to the rollout.
	}
	return names
}

const threadNameJournal = "session_index.jsonl"

func readThreadNames(ctx context.Context, root *os.Root) (map[string]string, fs.FileInfo, error) {
	names := make(map[string]string)
	info, err := sessionfiles.ReadLines(ctx, root, threadNameJournal, func(line []byte, _ bool) (bool, error) {
		var item struct {
			ID   string
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(line, &item) == nil && item.ID != "" && item.Name != "" {
			names[item.ID] = cleanTitle(item.Name)
		}
		return true, nil
	})
	return names, info, err
}

func readCatalogEntry(ctx context.Context, root *os.Root, path string, names map[string]string) (catalogEntry, error) {
	var entry catalogEntry
	var assistantTitle, toolTitle string
	var latest time.Time
	housekeeping := true
	var classifiedBytes int64
	visit := func(line []byte, terminated bool) (bool, error) {
		record, ok, err := decodeRecord(line, terminated)
		if names != nil && err == nil && ok {
			latest = later(latest, timestamp(record.Timestamp))
		}
		if entry.metadata.Ref.ID == "" {
			if err != nil || !ok {
				return true, err
			}
			entry.metadata, err = record.metadata()
			entry.metadata.Title = names[entry.metadata.Ref.ID]
			return err == nil && names != nil && entry.metadata.Title == "", err
		}
		if err != nil || !ok {
			return true, nil // A damaged transcript doesn't invalidate its header.
		}
		kind, title := record.titleCandidate(line)
		switch kind {
		case "user":
			entry.metadata.Title = title
			return title == "", nil
		case "assistant":
			assistantTitle = cmp.Or(assistantTitle, title)
		case "tool":
			toolTitle = cmp.Or(toolTitle, title)
		}
		return true, nil
	}

	var info fs.FileInfo
	var err error
	if names == nil {
		info, err = sessionfiles.ReadLines(ctx, root, path, visit)
	} else {
		info, err = sessionfiles.ReadEdgeLines(ctx, root, path, titleReadBudget, activityTailBudget, visit, func(line []byte, terminated bool) (bool, error) {
			if housekeeping {
				var ts string
				ts, housekeeping = sampleActivity(line)
				latest = later(latest, timestamp(ts))
				classifiedBytes += int64(len(line))
				if terminated {
					classifiedBytes++
				}
			} else {
				// Once there is evidence of activity, only timestamps are needed.
				var envelope struct{ Type, Timestamp string }
				if json.Unmarshal(line, &envelope) == nil && envelope.Type != "" {
					latest = later(latest, timestamp(envelope.Timestamp))
				}
			}
			return true, nil
		})
		if err == nil && entry.metadata.Ref.ID == "" && info.Size() > titleReadBudget {
			// A header with large instructions or tool schemas can exceed the title budget.
			entry, err = readCatalogEntry(ctx, root, path, nil)
			if err != nil || entry.path == "" {
				return entry, err
			}
			entry.metadata.Title = names[entry.metadata.Ref.ID]
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return catalogEntry{}, nil
	}
	if err != nil {
		return catalogEntry{}, err
	}
	entry.path = path
	entry.modified = info.ModTime()
	entry.metadata.SizeBytes = info.Size()
	if names != nil {
		entry.metadata.ModifiedAt = activityTime(path, entry.metadata.StartedAt, latest, entry.modified)
		// shortcut: keep sessions whose full snapshot did not fit in the tail sample; deepen the scan only if needed.
		entry.housekeeping = housekeeping && classifiedBytes == info.Size()
	}
	entry.metadata.Title = cmp.Or(entry.metadata.Title, assistantTitle, toolTitle)
	return entry, nil
}

func (r rolloutRecord) titleCandidate(line []byte) (kind, title string) {
	switch r.Type {
	case "event_msg":
		var item struct{ Type, Message string }
		if json.Unmarshal(r.Payload, &item) == nil {
			switch item.Type {
			case "user_message":
				return "user", cleanTitle(item.Message)
			case "agent_message":
				return "assistant", cleanTitle(item.Message)
			}
		}
	case "response_item":
		var record activityRecord
		if json.Unmarshal(line, &record) == nil {
			item := record.Payload
			switch item.Type {
			case "function_call", "custom_tool_call":
				return "tool", cleanTitle(item.Name)
			case "message":
				if item.Role == "user" {
					if kinds, valid := record.contentKinds(); valid && len(kinds) != 0 {
						return "user", cleanTitle(strings.Join(typedParts(record.Payload.Content, kinds), "\n"))
					}
				}
				if item.Role == "user" || item.Role == "assistant" {
					for _, part := range item.Content {
						if text, ok := part.text(); ok {
							if title := cleanTitle(text); title != "" {
								return item.Role, title
							}
						}
					}
				}
			}
		}
	}
	return "", ""
}

var (
	titleContextBlocks = func() *regexp.Regexp {
		tags := []string{
			"instructions", "user_instructions", "environment_context", "system-reminder", "system", "developer",
			"app-context", "permissions instructions", "skills_instructions", "apps_instructions", "plugins_instructions",
			"recommended_plugins", "collaboration_mode", "role", "operating_stance", "output", "turn_aborted",
		}
		for i, tag := range tags {
			tags[i] = `<` + tag + `(?:[ \t][^>\r\n]*)?>.*?</` + tag + `>`
		}
		return regexp.MustCompile("(?is)" + strings.Join(tags, "|"))
	}()
	titleAgentsHeading   = regexp.MustCompile(`(?i)^#[ \t]+agents\.md instructions[^\r\n]*(?:\r?\n|$)`)
	titleRequestHeading  = regexp.MustCompile(`(?im)^[ \t]*#{1,6}[ \t]+my request:[ \t]*`)
	titleRequestBlock    = regexp.MustCompile(`(?is)^<(task|request|user_query)>(.*?)</(task|request|user_query)>$`)
	titleLeadingMarkup   = regexp.MustCompile(`^</?[A-Za-z][A-Za-z0-9_:-]*(?:[\s/>]|$)`)
	titleScaffoldHeading = regexp.MustCompile(`(?i)^#{1,6}[ \t]+(?:(?:instructions|rules)[ \t]*(?:\r?\n|$)|rules for this run\b|operating rules\b|agents\.md instructions\b|files (?:pasted|mentioned) by the user:)`)
	titleMarkdownHeading = regexp.MustCompile(`^#{1,6}[ \t]+`)
)

func stripTitleContext(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "#") {
		if heading := titleAgentsHeading.FindStringIndex(text); heading != nil {
			body := strings.TrimSpace(text[heading[1]:])
			if strings.HasPrefix(strings.ToLower(body), "<instructions>") {
				text = body
			}
		}
	}
	if strings.Contains(text, "<") {
		text = strings.TrimSpace(titleContextBlocks.ReplaceAllString(text, "\n"))
	}
	return text
}

func cleanTitle(text string) string {
	text = stripTitleContext(text)
	if strings.Contains(text, "#") {
		if heading := titleRequestHeading.FindStringIndex(text); heading != nil {
			// A heading inside an unclosed context block is not a request.
			if titleLeadingMarkup.MatchString(text) {
				return ""
			}
			text = strings.TrimSpace(text[heading[1]:])
		}
	}
	if strings.HasPrefix(text, "<") {
		if block := titleRequestBlock.FindStringSubmatch(text); block != nil && strings.EqualFold(block[1], block[3]) {
			text = strings.TrimSpace(block[2])
		}
		if titleLeadingMarkup.MatchString(text) {
			return ""
		}
	}
	if strings.HasPrefix(text, "#") {
		if titleScaffoldHeading.MatchString(text) {
			return ""
		}
		if heading := titleMarkdownHeading.FindStringIndex(text); heading != nil {
			text, _, _ = strings.Cut(text[heading[1]:], "\n")
		}
	}
	return shortTitle(text)
}

func shortTitle(text string) string {
	title := strings.Join(strings.Fields(text), " ")
	const maxRunes = 120
	n := 0
	for i := range title {
		if n == maxRunes {
			return title[:i] + "…"
		}
		n++
	}
	return title
}
