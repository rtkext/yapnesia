package transcript

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"yapnesia/internal/domain/entity"
)

const episodeChunkBytes = 4096

var (
	referenceToken = regexp.MustCompile(`[\p{L}\p{N}_~@./+-]+`)
	inlineCode     = regexp.MustCompile("`([^`\n]+)`")
	symbolToken    = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}_][\p{L}\p{N}_]*)*$`)
)

func BuildEpisodes(ctx context.Context, entries []entity.SessionEntry) ([]entity.Episode, error) {
	var episodes []entity.Episode
	var current *entity.Episode
	var turn *entity.EpisodeTurn
	for ordinal, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, message := MessageText(entry)
		tool := entry.Kind == entity.SessionEntryToolCall || entry.Kind == entity.SessionEntryToolResult
		if !message && !tool {
			continue
		}
		human := message && entry.Role == "user"
		if current == nil || (human && current.Intent != "" && startsNewEpisode(firstDialogueLine(text))) {
			episodes = append(episodes, entity.Episode{})
			current = &episodes[len(episodes)-1]
			turn = nil
		}
		if turn == nil || human {
			current.Turns = append(current.Turns, entity.EpisodeTurn{})
			turn = &current.Turns[len(current.Turns)-1]
		}
		if tool {
			kind := entity.EpisodeToolCall
			if entry.Kind == entity.SessionEntryToolResult {
				kind = entity.EpisodeToolResult
			}
			turn.Chunks = append(turn.Chunks, entity.EpisodeChunk{
				Span: entity.EpisodeSpan{Entry: ordinal, Kind: kind, Role: entry.Role, CallID: entry.CallID},
				Text: clipBytes(strings.TrimSpace(entry.ToolName), 256),
			})
			continue
		}
		intent := human && current.Intent == ""
		if intent {
			current.Intent = clipBytes(strings.Join(strings.Fields(firstLine(strings.TrimSpace(text))), " "), 240)
		}
		if human && !acknowledges(text) {
			current.Completed = false
		}
		if err := visitEpisodeChunks(ctx, text, func(kind entity.EpisodeKind, start, end int, leading bool) {
			body := episodeSearchText(text, start, end)
			flags := entity.EpisodeView(0)
			if intent && kind == entity.EpisodeText {
				flags |= entity.EpisodeIntent
			}
			if kind == entity.EpisodeCode {
				flags |= entity.EpisodeImpl
			}
			if !human && leading && kind == entity.EpisodeText && reportsCompletion(text[start:]) {
				flags |= entity.EpisodeSummary
				current.Completed = true
			}
			turn.Chunks = append(turn.Chunks, entity.EpisodeChunk{
				Span:  entity.EpisodeSpan{Entry: ordinal, Start: start, End: end, Kind: kind, Role: entry.Role},
				Views: flags, Text: body, References: observedReferences(body, kind == entity.EpisodeCode),
			})
		}); err != nil {
			return nil, err
		}
	}
	return episodes, ctx.Err()
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

func firstDialogueLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		content := strings.TrimLeft(line, " ")
		if len(line)-len(content) >= 4 || strings.HasPrefix(content, "\t") {
			return ""
		}
		return strings.ToLower(strings.TrimSpace(content))
	}
	return ""
}

func startsNewEpisode(line string) bool {
	for _, prefix := range []string{
		"new task", "next task", "separate task", "different topic",
		"новая задача", "следующая задача", "отдельная задача", "другая задача", "теперь другая задача", "сменим тему",
	} {
		tail, ok := strings.CutPrefix(line, prefix)
		delimiter, _ := utf8.DecodeRuneInString(strings.TrimSpace(tail))
		if ok && strings.ContainsRune(":—–.", delimiter) {
			return true
		}
	}
	return false
}

func acknowledges(text string) bool {
	switch strings.Trim(strings.ToLower(text), " \r\n\t.,!👍") {
	case "спасибо", "ок", "окей", "отлично", "огонь", "да", "ok", "okay", "yes", "thanks", "thank you", "great":
		return true
	}
	return false
}

func reportsCompletion(block string) bool {
	line := firstDialogueLine(block)
	for _, acknowledgement := range []string{"да,", "yes,"} {
		if rest, ok := strings.CutPrefix(line, acknowledgement); ok {
			line = strings.TrimSpace(rest)
		}
	}
	for _, unresolved := range []string{"осталось", "ещё нужно", "еще нужно", "but still", "remaining", "not done"} {
		if strings.Contains(line, unresolved) {
			return false
		}
	}
	for _, status := range []string{"готово", "всё готово", "все готово", "done", "completed"} {
		tail, ok := strings.CutPrefix(line, status)
		delimiter, _ := utf8.DecodeRuneInString(strings.TrimSpace(tail))
		if ok && (tail == "" || strings.ContainsRune(".!:—–", delimiter)) {
			return true
		}
	}
	return false
}

// visitEpisodeChunks preserves source offsets. A fence is indexed as code even
// when it spans several bounded chunks or is left open in an interrupted log.
func visitEpisodeChunks(ctx context.Context, text string, visit func(entity.EpisodeKind, int, int, bool)) error {
	emit := func(kind entity.EpisodeKind, start, end int) error {
		leading := true
		for start < end {
			if err := ctx.Err(); err != nil {
				return err
			}
			part := clipBytes(text[start:end], episodeChunkBytes)
			if boundary := start + len(part); boundary < end && splitsEpisodeToken(text, boundary) {
				if cut := strings.LastIndexFunc(part, func(r rune) bool { return !episodeTokenRune(r) }); cut >= 0 {
					_, n := utf8.DecodeRuneInString(part[cut:])
					part = part[:cut+n]
				}
			}
			if strings.TrimSpace(part) != "" {
				visit(kind, start, start+len(part), leading)
				leading = false
			}
			start += len(part)
		}
		return nil
	}
	start, at := 0, 0
	var fence string
	for at < len(text) {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, _, newline := strings.Cut(text[at:], "\n")
		next := at + len(line)
		if newline {
			next++
		}
		marker, rest := fenceLine(line)
		switch {
		case fence != "":
			if strings.HasPrefix(marker, fence) && rest == "" {
				if err := emit(entity.EpisodeCode, start, next); err != nil {
					return err
				}
				start, fence = next, ""
			}
		case marker != "", strings.TrimSpace(line) == "":
			if err := emit(entity.EpisodeText, start, at); err != nil {
				return err
			}
			start = next
			if marker != "" {
				fence, start = marker, at
			}
		}
		at = next
	}
	if fence != "" {
		return emit(entity.EpisodeCode, start, at)
	}
	return emit(entity.EpisodeText, start, at)
}

func episodeTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || strings.ContainsRune("_~@./+-`", r)
}

func splitsEpisodeToken(text string, at int) bool {
	if at <= 0 || at >= len(text) {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(text[:at])
	after, _ := utf8.DecodeRuneInString(text[at:])
	return episodeTokenRune(before) && episodeTokenRune(after)
}

// An unbroken token may exceed the chunk budget. Keep its original spans but
// don't turn partial tokens into searchable words or exact references.
func episodeSearchText(text string, start, end int) string {
	part := text[start:end]
	delimiter := func(r rune) bool { return !episodeTokenRune(r) }
	if splitsEpisodeToken(text, start) {
		cut := strings.IndexFunc(part, delimiter)
		if cut < 0 {
			return ""
		}
		part = part[cut:]
	}
	if splitsEpisodeToken(text, end) {
		cut := strings.LastIndexFunc(part, delimiter)
		if cut < 0 {
			return ""
		}
		_, n := utf8.DecodeRuneInString(part[cut:])
		part = part[:cut+n]
	}
	return part
}

func fenceLine(line string) (string, string) {
	content := strings.TrimLeft(line, " ")
	if len(line)-len(content) >= 4 {
		return "", ""
	}
	line = content
	if !strings.HasPrefix(line, "```") && !strings.HasPrefix(line, "~~~") {
		return "", ""
	}
	i := 3
	for i < len(line) && line[i] == line[0] {
		i++
	}
	return line[:i], strings.TrimSpace(line[i:])
}

func clipBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func observedReferences(text string, code bool) []entity.EpisodeReference {
	var out []entity.EpisodeReference
	seen := make(map[entity.EpisodeReference]bool)
	add := func(kind entity.EpisodeReferenceKind, value string) {
		ref := entity.EpisodeReference{Kind: kind, Value: value}
		if !seen[ref] && len(value) <= 1024 {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	scan := func(body string, symbols bool) {
		for _, token := range referenceToken.FindAllString(body, -1) {
			value := strings.TrimRight(token, "./")
			switch {
			case resemblesPath(value):
				add(entity.EpisodeFile, value)
			case symbols && symbolToken.MatchString(value):
				add(entity.EpisodeSymbol, value)
			}
		}
	}
	if code {
		scan(text, true)
	} else {
		scan(text, false)
		for _, match := range inlineCode.FindAllStringSubmatch(text, -1) {
			scan(match[1], true)
		}
	}
	return out
}

func resemblesPath(value string) bool {
	if strings.Contains(value, "/") && !strings.HasPrefix(value, "//") {
		return len(value) > 1
	}
	_, suffix, found := strings.Cut(value, ".")
	switch strings.ToLower(suffix) {
	case "go", "rs", "py", "js", "ts", "tsx", "jsx", "java", "kt", "c", "cc", "cpp", "h", "hpp",
		"yaml", "yml", "toml", "json", "sql", "md", "sh", "txt", "proto", "mod", "sum":
		return found
	}
	return false
}

// EpisodeQueryReferences extracts exact references without interpreting FTS syntax.
func EpisodeQueryReferences(query string) []string {
	out := []string{strings.TrimSpace(query)}
	for _, ref := range observedReferences(query, false) {
		out = append(out, ref.Value)
	}
	return out
}

// EpisodeSpanText resolves an already revision-checked span without searching
// for similar text at a different location.
func EpisodeSpanText(entry entity.SessionEntry, span entity.EpisodeSpan) (string, bool) {
	if span.Role != entry.Role {
		return "", false
	}
	switch span.Kind {
	case entity.EpisodeToolCall, entity.EpisodeToolResult:
		return entry.ToolName, string(span.Kind) == entry.Kind && span.CallID == entry.CallID && span.Start == 0 && span.End == 0
	case entity.EpisodeText, entity.EpisodeCode:
		text, visible := MessageText(entry)
		if !visible || span.Start < 0 || span.End <= span.Start || span.End > len(text) {
			return "", false
		}
		part := text[span.Start:span.End]
		return part, utf8.ValidString(part)
	default:
		return "", false
	}
}
