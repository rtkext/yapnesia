package opencode

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

type legacyHistory struct{ path string }

type legacySession struct {
	ID, ParentID, ProjectID, Directory, Title string
	Time                                      struct{ Created, Updated int64 }
	digest                                    [sha256.Size]byte
}

func (s legacySession) matches(id, project string) bool {
	return s.ID == id && (s.ProjectID == "" || s.ProjectID == project)
}

type legacyMessage struct {
	ID, SessionID, Role, ProviderID, ModelID string
	Model                                    struct{ ProviderID, ModelID string }
	Time                                     struct{ Created, Completed int64 }
	Tokens                                   json.RawMessage
	digest                                   [sha256.Size]byte
	size                                     int64
}

func (m legacyMessage) model() string {
	provider, model := m.ProviderID, m.ModelID
	if model == "" {
		provider, model = m.Model.ProviderID, m.Model.ModelID
	}
	return usageModel(provider, model)
}

type legacyPart struct {
	ID, SessionID, MessageID, Type, CallID string
	Time                                   struct{ Created, End int64 }
	Tokens                                 json.RawMessage
}

func (l legacyHistory) open(ctx context.Context) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("OpenCode legacy storage is not a directory")
	}
	root, err := os.OpenRoot(l.path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("OpenCode legacy storage changed while opening")
	}
	return root, nil
}

func legacyID(id string) bool {
	return filepath.IsLocal(id) && id != "." && !strings.ContainsAny(id, "/\\\x00")
}

func legacyRecordName(entry fs.DirEntry) string {
	id, ok := strings.CutSuffix(entry.Name(), ".json")
	if ok && entry.Type().IsRegular() && legacyID(id) {
		return id
	}
	return ""
}

func legacyDir(ctx context.Context, root *os.Root, dir string) ([]fs.DirEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Do not accept symlinked storage directories or project/message subdirectories.
	for _, name := range []string{filepath.Dir(dir), dir} {
		if name == "." {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func legacyJSON[T any](ctx context.Context, root *os.Root, name string) (record T, raw []byte, err error) {
	const limit = 16 << 20
	opening, err := root.Lstat(name)
	if err != nil {
		return record, nil, err
	}
	if !opening.Mode().IsRegular() {
		return record, nil, nil
	}
	if opening.Size() > limit {
		return record, nil, sessionfiles.ErrLineTooLong
	}
	info, err := sessionfiles.ReadPrefixLines(ctx, root, name, limit, func(line []byte, terminated bool) (bool, error) {
		raw = append(raw, line...)
		if terminated {
			raw = append(raw, '\n')
		}
		return true, nil
	})
	if err != nil {
		return record, nil, err
	}
	if info.Size() > limit {
		return record, nil, sessionfiles.ErrLineTooLong
	}
	if int64(len(raw)) != info.Size() {
		return record, nil, io.ErrUnexpectedEOF
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return record, nil, err
	}
	return record, raw, nil
}

type legacyReadMode bool

const (
	legacyLenient legacyReadMode = false
	legacyStrict  legacyReadMode = true
)

func walkLegacyRecords[T any](ctx context.Context, root *os.Root, dir, wanted string, mode legacyReadMode, visit func(string, T, []byte) bool) (bool, error) {
	entries, err := legacyDir(ctx, root, dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		id := legacyRecordName(entry)
		if id == "" || (wanted != "" && id != wanted) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		record, raw, err := legacyJSON[T](ctx, root, path)
		if err != nil && mode == legacyStrict {
			return false, fmt.Errorf("incomplete OpenCode legacy record %s: %w", path, err)
		}
		if raw != nil && !visit(id, record, raw) {
			return false, ctx.Err()
		}
	}
	return true, ctx.Err()
}

func readLegacySessions(ctx context.Context, root *os.Root, wanted string) (map[string]legacySession, error) {
	projects, err := legacyDir(ctx, root, "session")
	if err != nil {
		return nil, err
	}
	out := make(map[string]legacySession)
	for _, project := range projects {
		if !project.IsDir() || !legacyID(project.Name()) {
			continue
		}
		more, err := walkLegacyRecords(ctx, root, filepath.Join("session", project.Name()), wanted, legacyLenient, func(id string, session legacySession, raw []byte) bool {
			if _, present := out[id]; present {
				return true
			}
			if !session.matches(id, project.Name()) {
				return true
			}
			session.digest = sha256.Sum256(raw)
			out[id] = session
			return wanted == ""
		})
		if err != nil || !more {
			return out, err
		}
	}
	return out, ctx.Err()
}

func readLegacyMessages(ctx context.Context, root *os.Root, sessionID string, mode legacyReadMode) ([]legacyMessage, error) {
	var out []legacyMessage
	_, err := walkLegacyRecords(ctx, root, filepath.Join("message", sessionID), "", mode, func(id string, msg legacyMessage, raw []byte) bool {
		if msg.ID == id && msg.SessionID == sessionID && (msg.Role == "user" || msg.Role == "assistant") {
			msg.digest, msg.size = sha256.Sum256(raw), int64(len(raw))
			out = append(out, msg)
		}
		return true
	})
	if err != nil {
		return out, err
	}
	slices.SortStableFunc(out, func(a, b legacyMessage) int { return cmp.Compare(a.Time.Created, b.Time.Created) })
	return out, ctx.Err()
}

func (m legacyMessage) walkParts(ctx context.Context, root *os.Root, mode legacyReadMode, visit func(legacyPart, []byte) bool) (bool, error) {
	return walkLegacyRecords(ctx, root, filepath.Join("part", m.ID), "", mode, func(id string, part legacyPart, raw []byte) bool {
		return part.ID != id || part.MessageID != m.ID || part.SessionID != m.SessionID || visit(part, raw)
	})
}

func (m legacyMessage) visitEntry(part legacyPart, raw []byte, visit func(entity.SessionEntry) bool) bool {
	return visitPartAsRole(raw, part.Type, part.CallID, m.Role, millis(m.Time.Created), visit)
}

func (s legacySession) metadata() entity.SessionMetadata {
	if !legacyID(s.ParentID) {
		s.ParentID = ""
	}
	row := sessionRow{id: s.ID, parent: s.ParentID, directory: s.Directory, title: s.Title, created: s.Time.Created, updated: s.Time.Updated}
	return row.metadata()
}

func describeLegacy(ctx context.Context, root *os.Root, s legacySession, messages []legacyMessage, complete bool, mode legacyReadMode) (entity.SessionInspection, bool, error) {
	out := entity.SessionInspection{Metadata: s.metadata()}
	for i := len(messages) - 1; i >= 0; i-- {
		if model := messages[i].model(); model != "" {
			out.Metadata.Model = model
			break
		}
	}
	var visible bool
	visit := func(entry entity.SessionEntry) bool {
		visible = true
		if entry.Role == "user" && out.Metadata.Title == "" {
			out.Metadata.Title = strings.Join(strings.Fields(entry.Text), " ")
		}
		if complete {
			out.Entries = append(out.Entries, entry)
			out.Metadata.ModifiedAt = maxTime(out.Metadata.ModifiedAt, entry.Timestamp)
		}
		return complete || out.Metadata.Title == ""
	}
	digest := sha256.New()
	digest.Write(s.digest[:])
	for _, msg := range messages {
		if complete {
			digest.Write(msg.digest[:])
			out.Metadata.SizeBytes += msg.size
		}
		more, err := msg.walkParts(ctx, root, mode, func(part legacyPart, raw []byte) bool {
			if complete {
				sum := sha256.Sum256(raw)
				digest.Write(sum[:])
				out.Metadata.SizeBytes += int64(len(raw))
			}
			return msg.visitEntry(part, raw, visit)
		})
		if err != nil {
			return out, visible, err
		}
		if !more {
			break
		}
	}
	if complete {
		out.Revision = "legacy:" + hex.EncodeToString(digest.Sum(nil))
	}
	return out, visible, ctx.Err()
}

func (l legacyHistory) list(ctx context.Context) ([]entity.SessionMetadata, error) {
	root, err := l.open(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	sessions, err := readLegacySessions(ctx, root, "")
	if err != nil {
		return nil, err
	}
	metadata := make(map[string]entity.SessionMetadata)
	for _, s := range sessions {
		messages, err := readLegacyMessages(ctx, root, s.ID, legacyLenient)
		if err != nil {
			return nil, err
		}
		view, visible, err := describeLegacy(ctx, root, s, messages, false, legacyLenient)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		metadata[s.ID] = view.Metadata
		for id := view.Metadata.ParentRef.ID; ; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			parent, found := sessions[id]
			if _, seen := metadata[id]; seen || !found {
				break
			}
			ancestor := parent.metadata()
			metadata[id] = ancestor
			id = ancestor.ParentRef.ID
		}
	}
	out := make([]entity.SessionMetadata, 0, len(metadata))
	for _, m := range metadata {
		out = append(out, m)
	}
	slices.SortFunc(out, entity.CompareSessionMetadata)
	return out, ctx.Err()
}

func (l legacyHistory) refresh(ctx context.Context, id, previous string) (*entity.SessionInspection, error) {
	if !legacyID(id) {
		return nil, ports.ErrSessionNotFound
	}
	root, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, ports.ErrSessionNotFound
	}
	defer root.Close()
	sessions, err := readLegacySessions(ctx, root, id)
	if err != nil {
		return nil, err
	}
	s, found := sessions[id]
	if !found {
		return nil, ports.ErrSessionNotFound
	}
	messages, err := readLegacyMessages(ctx, root, id, legacyLenient)
	if err != nil {
		return nil, err
	}
	view, _, err := describeLegacy(ctx, root, s, messages, true, legacyLenient)
	if err != nil || view.Revision == previous {
		return nil, err
	}
	return &view, nil
}

func (l legacyHistory) matchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	if len(ids) == 0 {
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
	var hits []string
	for _, id := range ids {
		if _, found := sessions[id]; !found {
			continue
		}
		messages, err := readLegacyMessages(ctx, root, id, legacyLenient)
		if err != nil {
			return hits, err
		}
		for _, msg := range messages {
			more, err := msg.walkParts(ctx, root, legacyLenient, func(part legacyPart, raw []byte) bool {
				return msg.visitEntry(part, raw, func(entry entity.SessionEntry) bool { return !match(entry) })
			})
			if err != nil {
				return hits, err
			}
			if !more {
				hits = append(hits, id)
				break
			}
		}
	}
	return hits, ctx.Err()
}
