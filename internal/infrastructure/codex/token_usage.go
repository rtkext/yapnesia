package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type tokenRollout struct {
	entry   catalogEntry
	totals  entity.TokenUsageTotals
	events  *[]entity.TokenUsageEvent
	issue   error
	stamps  []tokenStamp
	fork    string
	copied  bool
	pending []tokenDelta
}

type tokenFingerprint struct {
	turn   string
	digest [sha256.Size]byte
}

type tokenStamp struct {
	fingerprint tokenFingerprint
	at          time.Time
}

type tokenDelta struct {
	index int
	at    time.Time
	key   entity.TokenUsageKey
	usage entity.TokenUsage
}

func (r *SessionRepository) ReadTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	root, err := r.openHome(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()

	files, err := sessionfiles.ScanAvailable(ctx, root, []string{"sessions", "archived_sessions"}, isTokenRollout, func(ctx context.Context, path string) (tokenRollout, error) {
		return readAvailableTokenRollout(ctx, root, path, since, until, nil)
	})
	preferred := make(map[string]tokenRollout)
	for _, file := range files {
		if id := file.entry.metadata.Ref.ID; id != "" {
			if previous, ok := preferred[id]; !ok || file.entry.preferredTo(previous.entry) {
				preferred[id] = file
			}
		}
	}
	totals := make(entity.TokenUsageTotals)
	for _, file := range preferred {
		forkErr := file.mergeFork(preferred[file.fork])
		totals.Merge(file.totals)
		if err == nil {
			err = errors.Join(file.issue, forkErr)
		}
	}
	return totals, err
}

func isTokenRollout(name string) bool {
	return isRollout(strings.TrimSuffix(name, ".zst"))
}

func readAvailableTokenRollout(ctx context.Context, root *os.Root, path string, since, until time.Time, events *[]entity.TokenUsageEvent) (tokenRollout, error) {
	plain, compressed := strings.CutSuffix(path, ".zst")
	if compressed {
		if info, err := root.Lstat(plain); err == nil && info.Mode().IsRegular() {
			return tokenRollout{}, nil
		}
	}
	file, err := readTokenRollout(ctx, root, path, since, until, events)
	if !compressed && errors.Is(err, fs.ErrNotExist) {
		// Codex publishes the compressed replacement before removing the original.
		file, err = readTokenRollout(ctx, root, path+".zst", since, until, events)
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil // The rollout may have moved to the archive.
	}
	return file, err
}

// Older Codex versions rewrote timestamps on copied rollout items. Their
// original payloads and turn IDs still identify the inherited counter prefix.
func (file *tokenRollout) mergeFork(parent tokenRollout) error {
	if len(file.pending) == 0 {
		return nil
	}
	stamps := make(map[tokenFingerprint]struct{})
	for _, stamp := range parent.stamps {
		if started := file.entry.metadata.StartedAt; started.IsZero() || !stamp.at.After(started) {
			stamps[stamp.fingerprint] = struct{}{}
		}
	}
	prefix := 0
	for _, stamp := range file.stamps {
		if _, ok := stamps[stamp.fingerprint]; !ok {
			break
		}
		prefix++
	}
	if file.copied && prefix == 0 && (parent.entry.metadata.Ref.ID == "" || len(stamps) > 0) {
		// shortcut: omit a legacy copied fork with no identifiable baseline,
		// match complete parent and child histories if a format stops preserving the prefix.
		return fmt.Errorf("%s: could not identify copied token history", file.entry.path)
	}
	for _, row := range file.pending {
		if row.index >= prefix {
			file.add(row.at, row.key, row.usage)
		}
	}
	return nil
}

func (file *tokenRollout) add(at time.Time, key entity.TokenUsageKey, delta entity.TokenUsage) {
	if file.events != nil {
		*file.events = append(*file.events, entity.TokenUsageEvent{At: at, Model: key.Model, Project: key.Project, Usage: delta})
		return
	}
	if file.totals == nil {
		file.totals = make(entity.TokenUsageTotals)
	}
	file.totals.Add(key, delta)
}

type tokenCounters struct {
	Total  *int64 `json:"total_tokens"`
	Input  *int64 `json:"input_tokens"`
	Cached *int64 `json:"cached_input_tokens"`
}

func (c tokenCounters) knowsCache() bool {
	return c.Input != nil && c.Cached != nil && *c.Cached >= 0 && *c.Input >= *c.Cached && *c.Input <= *c.Total
}

func (c tokenCounters) usage() entity.TokenUsage {
	u := entity.TokenUsage{Total: *c.Total}
	if c.knowsCache() {
		u.CacheableInput, u.CachedInput = *c.Input, *c.Cached
	}
	return u
}

func readTokenRollout(ctx context.Context, root *os.Root, path string, since, until time.Time, events *[]entity.TokenUsageEvent) (tokenRollout, error) {
	file := tokenRollout{entry: catalogEntry{path: path}, events: events}
	var key entity.TokenUsageKey
	var previous tokenCounters
	var previousAt time.Time
	var lineage struct {
		ForkID    string          `json:"forked_from_id"`
		Ordinal   *int            `json:"subagent_history_start_ordinal"`
		Reference json.RawMessage `json:"history_base"`
	}
	var turnID string
	var owned bool
	var responses map[string]struct{}
	ordinal := -1
	info, err := sessionfiles.ReadAvailableLines(ctx, root, path, func(line []byte, terminated bool) (bool, error) {
		ordinal++
		if file.entry.metadata.Ref.ID != "" && !bytes.Contains(line, []byte(`"token_count"`)) &&
			!bytes.Contains(line, []byte(`"turn_context"`)) &&
			!bytes.Contains(line, []byte(`"token_usage_record"`)) &&
			(file.fork == "" || owned || (!bytes.Contains(line, []byte(`"session_meta"`)) && !bytes.Contains(line, []byte(`"thread_settings_applied"`)))) {
			return true, nil
		}
		record, ok, err := decodeRecord(line, terminated)
		if err != nil || !ok {
			return true, err
		}
		if file.entry.metadata.Ref.ID == "" {
			metadata, err := record.metadata()
			file.entry.metadata = metadata
			key = entity.TokenUsageKey{Agent: metadata.Ref.Source, Model: metadata.Model, Project: metadata.CWD}
			if err == nil {
				err = decodePayload(record, &lineage)
				file.fork = lineage.ForkID
				owned = file.fork == "" || (len(lineage.Reference) > 0 && !bytes.Equal(lineage.Reference, []byte("null")))
			}
			return true, err
		}
		switch record.Type {
		case "session_meta":
			file.copied = true
		case "turn_context":
			var turn struct {
				Model, CWD string
				ID         string `json:"turn_id"`
			}
			if err := decodePayload(record, &turn); err != nil {
				return false, err
			}
			turnID = turn.ID
			if turn.Model != "" {
				key.Model = turn.Model
			}
			if turn.CWD != "" {
				key.Project = turn.CWD
			}
		case "token_usage_record":
			var response struct {
				ThreadID   string `json:"thread_id"`
				ResponseID string `json:"response_id"`
				Usage      tokenCounters
			}
			if err := decodePayload(record, &response); err != nil {
				return false, err
			}
			at := timestamp(record.Timestamp)
			if response.ThreadID != file.entry.metadata.Ref.ID || response.ResponseID == "" ||
				response.Usage.Total == nil || *response.Usage.Total < 0 || at.IsZero() || at.After(until) {
				return true, nil
			}
			// Newer Codex writes durable per-response usage before its UI snapshot.
			if responses == nil {
				responses = make(map[string]struct{})
			}
			if _, seen := responses[response.ResponseID]; !seen {
				if !at.Before(since) && *response.Usage.Total > 0 {
					file.add(at, key, response.Usage.usage())
				}
				responses[response.ResponseID] = struct{}{}
			}
		case "event_msg":
			var event struct {
				Type     string
				ThreadID string `json:"thread_id"`
				Info     struct {
					Total tokenCounters `json:"total_token_usage"`
					Last  tokenCounters `json:"last_token_usage"`
				}
			}
			if err := decodePayload(record, &event); err != nil {
				return false, err
			}
			if file.fork != "" && event.Type == "thread_settings_applied" && event.ThreadID == file.entry.metadata.Ref.ID {
				owned = true
				return true, nil
			}
			at, usage := timestamp(record.Timestamp), event.Info.Total
			if responses != nil || event.Type != "token_count" || usage.Total == nil || *usage.Total < 0 ||
				at.IsZero() || at.Before(previousAt) || at.After(until) {
				return true, nil
			}
			if previous.Total != nil && *usage.Total == *previous.Total {
				// A repeated report can supply missing counters without adding usage.
				if usage.knowsCache() {
					previous = usage
				}
				previousAt = at
				return true, nil
			}
			index := len(file.stamps)
			file.stamps = append(file.stamps, tokenStamp{tokenFingerprint{turnID, sha256.Sum256(record.Payload)}, at})
			delta := entity.TokenUsage{Total: *usage.Total}
			input, cached := int64(0), int64(0)
			cacheKnown := usage.knowsCache()
			if previous.Total != nil && *usage.Total > *previous.Total {
				delta.Total -= *previous.Total
				if previous.knowsCache() {
					input, cached = *previous.Input, *previous.Cached
				} else {
					cacheKnown = false
				}
			}
			if cacheKnown {
				input, cached = *usage.Input-input, *usage.Cached-cached
				if cached >= 0 && input >= cached && input <= delta.Total {
					delta.CacheableInput, delta.CachedInput = input, cached
				}
			}
			if file.fork != "" && previous.Total == nil {
				last := event.Info.Last
				if last.Total != nil && *last.Total >= 0 && *last.Total < delta.Total {
					delta = last.usage()
				} else if last.Total == nil && !file.copied && !at.Before(since) {
					file.issue = fmt.Errorf("%s: fork lacks an initial usage delta", path)
					delta = entity.TokenUsage{}
				}
			}
			if !at.Before(since) && delta.Total > 0 {
				switch {
				case owned || (lineage.Ordinal != nil && ordinal >= *lineage.Ordinal):
					file.add(at, key, delta)
				case lineage.Ordinal == nil:
					file.pending = append(file.pending, tokenDelta{index, at, key, delta})
				}
			}
			previous, previousAt = usage, at
		}
		return true, nil
	})
	if info == nil || (err != nil && file.entry.metadata.Ref.ID == "") {
		return tokenRollout{}, err
	}
	file.entry.modified = info.ModTime()
	file.entry.metadata.SizeBytes = info.Size()
	file.issue = errors.Join(file.issue, err)
	return file, nil
}
