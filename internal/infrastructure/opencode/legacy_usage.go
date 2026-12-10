package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"time"

	"yapnesia/internal/domain/entity"
)

func (l legacyHistory) lastPromptAt(ctx context.Context) time.Time {
	root, err := l.open(ctx)
	if err != nil || root == nil {
		return time.Time{}
	}
	defer root.Close()
	sessions, err := readLegacySessions(ctx, root, "")
	if err != nil {
		return time.Time{}
	}
	var latest time.Time
	for id, session := range sessions {
		messages, err := readLegacyMessages(ctx, root, id, legacyLenient)
		if err != nil {
			return time.Time{}
		}
		for i := len(messages) - 1; i >= 0; i-- {
			msg := messages[i]
			at := millis(msg.Time.Created)
			if !at.After(latest) {
				break
			}
			if msg.Role != "user" || msg.Time.Created < session.Time.Created {
				continue
			}
			more, err := msg.walkParts(ctx, root, legacyLenient, func(part legacyPart, raw []byte) bool {
				return msg.visitEntry(part, raw, func(entity.SessionEntry) bool { return false })
			})
			if err != nil {
				return time.Time{}
			}
			if !more {
				latest = at
				break
			}
		}
	}
	return latest
}

func legacyInWindow(stamp int64, since, until time.Time) bool {
	return stamp > 0 && !time.UnixMilli(stamp).Before(since) && !time.UnixMilli(stamp).After(until)
}

func legacyHasTokens(raw json.RawMessage) bool { return len(raw) != 0 && raw[0] == '{' }

func walkLegacyTokens(ctx context.Context, root *os.Root, session legacySession, messages []legacyMessage, since, until time.Time, mode legacyReadMode, visit func(legacyMessage, int64, []byte)) error {
	for _, msg := range messages {
		// Forked legacy sessions copy messages with the original creation times.
		if msg.Role != "assistant" || msg.Time.Created < session.Time.Created {
			continue
		}
		if millis(msg.Time.Created).After(until) || (msg.Time.Completed > 0 && millis(msg.Time.Completed).Before(since)) {
			continue
		}
		var haveStep bool
		_, err := msg.walkParts(ctx, root, mode, func(part legacyPart, _ []byte) bool {
			if part.Type != "step-finish" || !legacyHasTokens(part.Tokens) {
				return true
			}
			haveStep = true
			// Legacy step-finish records normally have no timestamp of their own.
			stamp := part.Time.End
			if stamp <= 0 {
				stamp = part.Time.Created
			}
			if stamp <= 0 || (msg.Time.Completed > 0 && stamp > msg.Time.Completed) {
				stamp = msg.Time.Completed
			}
			if legacyInWindow(stamp, since, until) {
				visit(msg, stamp, part.Tokens)
			}
			return true
		})
		if err != nil {
			return err
		}
		if !haveStep && legacyHasTokens(msg.Tokens) && legacyInWindow(msg.Time.Completed, since, until) {
			visit(msg, msg.Time.Completed, msg.Tokens)
		}
	}
	return ctx.Err()
}

func (l legacyHistory) recentSessionUsage(ctx context.Context, since, until time.Time) ([]entity.SessionUsage, error) {
	if !until.After(since) {
		return nil, nil
	}
	root, err := l.open(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	sessions, err := readLegacySessions(ctx, root, "")
	if err != nil {
		return nil, err
	}
	var out []entity.SessionUsage
	scale := float64(time.Hour) / float64(until.Sub(since))
	for _, session := range sessions {
		if !legacyInWindow(session.Time.Updated, since, until) {
			continue
		}
		messages, err := readLegacyMessages(ctx, root, session.ID, legacyLenient)
		if err != nil {
			return out, err
		}
		view, visible, err := describeLegacy(ctx, root, session, messages, false, legacyLenient)
		if err != nil {
			return out, err
		}
		if !visible {
			continue
		}
		usage := entity.SessionUsage{Session: view.Metadata, ParentTitle: cleanPrompt(sessions[view.Metadata.ParentRef.ID].Title)}
		err = walkLegacyTokens(ctx, root, session, messages, since, until, legacyLenient, func(_ legacyMessage, _ int64, raw []byte) {
			count, known := freshV1Tokens(raw)
			if known {
				if usage.TokensPerHour == nil {
					usage.TokensPerHour = new(float64)
				}
				*usage.TokensPerHour += scale * count
			}
		})
		if err != nil {
			return out, err
		}
		out = append(out, usage)
	}
	slices.SortFunc(out, func(a, b entity.SessionUsage) int { return entity.CompareSessionMetadata(a.Session, b.Session) })
	return out, ctx.Err()
}

func (l legacyHistory) readTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	root, err := l.open(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	sessions, err := readLegacySessions(ctx, root, "")
	if err != nil {
		return nil, err
	}
	totals := make(entity.TokenUsageTotals)
	var invalid int
	for _, session := range sessions {
		messages, readErr := readLegacyMessages(ctx, root, session.ID, legacyLenient)
		if readErr != nil {
			err = readErr
			break
		}
		err = walkLegacyTokens(ctx, root, session, messages, since, until, legacyLenient, func(msg legacyMessage, _ int64, raw []byte) {
			key := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode, Project: session.Directory, Model: msg.model()}
			count, ok := historicalTokens(raw, sqliteV1)
			if !ok || count.Total > math.MaxInt64-totals[key].Total {
				invalid++
				return
			}
			if count.Total > 0 {
				totals.Add(key, count)
			}
		})
		if err != nil {
			break
		}
	}
	if invalid != 0 {
		err = errors.Join(err, fmt.Errorf("skipped %d invalid token records", invalid))
	}
	return totals, errors.Join(err, ctx.Err())
}
