package usecases

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/application/transcript"
	"yapnesia/internal/domain/entity"
)

type SearchPattern struct {
	expression *regexp.Regexp
	literal    string
}

func CompileSearchPattern(text string) (SearchPattern, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return SearchPattern{}, nil
	}
	var pattern, segment strings.Builder
	var literal string
	longest := 2
	flush := func() {
		text := segment.String()
		pattern.WriteString(regexp.QuoteMeta(text))
		if count := utf8.RuneCountInString(text); count > longest && !strings.ContainsRune(text, 0) {
			literal, longest = text, count
		}
		segment.Reset()
	}
	wildcard := false
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '%', '_':
			flush()
			pattern.WriteByte('.')
			if text[i] == '%' {
				pattern.WriteByte('*')
			}
			wildcard = true
		default:
			if text[i] == '\\' && i+1 < len(text) && strings.ContainsRune(`\%_`, rune(text[i+1])) {
				i++
			}
			segment.WriteByte(text[i])
		}
	}
	flush()
	expr := pattern.String()
	if wildcard {
		expr = "^" + expr + "$"
	}
	compiled, err := regexp.Compile("(?is)" + expr)
	return SearchPattern{expression: compiled, literal: literal}, err
}

func (p SearchPattern) Match(field string) bool {
	return p.expression != nil && p.expression.MatchString(field)
}

type SessionSearchUseCase struct {
	repositories []ports.SessionTranscriptRepository
}

func NewSessionSearchUseCase(repositories []ports.SessionTranscriptRepository) SessionSearchUseCase {
	return SessionSearchUseCase{repositories: repositories}
}

func (u SessionSearchUseCase) Execute(ctx context.Context, pattern SearchPattern, refs []entity.SessionRef) (map[entity.SessionRef]bool, error) {
	if pattern.expression == nil {
		return nil, nil
	}
	bySource := make(map[entity.SessionSource][]string)
	for _, ref := range refs {
		bySource[ref.Source] = append(bySource[ref.Source], ref.ID)
	}
	hits := make(map[entity.SessionRef]bool)
	var failures error
	for source, ids := range bySource {
		if err := ctx.Err(); err != nil {
			return hits, errors.Join(failures, err)
		}
		index := slices.IndexFunc(u.repositories, func(r ports.SessionTranscriptRepository) bool { return r.Source() == source })
		if index < 0 {
			failures = errors.Join(failures, fmt.Errorf("%w: %q", ErrUnsupportedSessionSource, source))
			continue
		}
		matches, err := u.repositories[index].MatchTranscripts(ctx, ids, func(entry entity.SessionEntry) bool {
			text, visible := transcript.MessageText(entry)
			return visible && pattern.Match(text)
		})
		failures = errors.Join(failures, err)
		for _, id := range matches {
			hits[entity.SessionRef{Source: source, ID: id}] = true
		}
	}
	return hits, failures
}
