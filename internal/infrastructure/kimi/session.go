package kimi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

const smallFileLimit = 1 << 20

type SessionRepository struct {
	home, binary string
	pinHome      bool
}

func NewSessionRepository(home string) *SessionRepository {
	return &SessionRepository{home: home, binary: "kimi"}
}

func (*SessionRepository) Source() entity.SessionSource { return entity.SessionSourceKimi }

func (r *SessionRepository) openHome(ctx context.Context) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(r.home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return root, err
}

type indexRow struct {
	ID      string `json:"sessionId"`
	Dir     string `json:"sessionDir"`
	WorkDir string `json:"workDir"`
}
type sessionState struct {
	IsCustomTitle        bool
	Title, LastPrompt    string
	CreatedAt, UpdatedAt int64
}
type catalogSession struct {
	row   indexRow
	agent string
}

func readSmall(ctx context.Context, root *os.Root, path string) ([]byte, error) {
	var bytes []byte
	info, err := sessionfiles.ReadPrefixLines(ctx, root, path, smallFileLimit, func(line []byte, terminated bool) (bool, error) {
		bytes = append(bytes, line...)
		if terminated {
			bytes = append(bytes, '\n')
		}
		return true, nil
	})
	if err == nil && info.Size() > smallFileLimit {
		return nil, errors.New("Kimi metadata file too large")
	}
	return bytes, err
}

func sessionDir(home, dir, id string) (string, bool) {
	if filepath.IsAbs(dir) {
		var err error
		dir, err = filepath.Rel(home, dir)
		if err != nil {
			return "", false
		}
	}
	dir = filepath.ToSlash(dir)
	parts := strings.Split(dir, "/")
	return dir, fs.ValidPath(dir) && len(parts) == 3 && parts[0] == "sessions" && parts[2] == id
}

func decodeIndexRow(home string, line []byte) (indexRow, bool) {
	var row indexRow
	if json.Unmarshal(line, &row) != nil {
		return indexRow{}, false
	}
	dir, ok := sessionDir(home, row.Dir, row.ID)
	row.Dir = dir
	return row, ok
}

const indexJournal = "session_index.jsonl"

func (r *SessionRepository) index(ctx context.Context, root *os.Root) (map[string]indexRow, error) {
	rows := make(map[string]indexRow)
	_, err := sessionfiles.ReadLines(ctx, root, indexJournal, func(line []byte, _ bool) (bool, error) {
		if row, ok := decodeIndexRow(r.home, line); ok {
			rows[row.ID] = row
		}
		return true, nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return rows, err
}

func validAgent(agent string) bool {
	if agent == "main" {
		return true
	}
	suffix, ok := strings.CutPrefix(agent, "agent-")
	return ok && suffix != "" && strings.Trim(suffix, "0123456789") == ""
}
func (s catalogSession) wire() string { return s.row.Dir + "/agents/" + s.agent + "/wire.jsonl" }
func stateTitle(state sessionState) string {
	title := state.Title
	if !state.IsCustomTitle {
		title = strings.TrimSpace(withoutKimiPreamble(title))
	}
	if title == "" {
		title = strings.TrimSpace(withoutKimiPreamble(state.LastPrompt))
	}
	return title
}

func (s catalogSession) ref() entity.SessionRef {
	ref := entity.SessionRef{Source: entity.SessionSourceKimi, ID: s.row.ID}
	if s.agent != "main" {
		ref.ID += "/" + s.agent
	}
	return ref
}

func (s catalogSession) metadata(state sessionState, info fs.FileInfo) entity.SessionMetadata {
	m := entity.SessionMetadata{
		Ref:        s.ref(),
		CWD:        s.row.WorkDir,
		Title:      stateTitle(state),
		StartedAt:  kimiTime(state.CreatedAt),
		ModifiedAt: kimiTime(state.UpdatedAt),
		SizeBytes:  info.Size(),
	}
	if s.agent != "main" {
		m.Title = s.agent
		m.IsSubagent = true
		m.ParentRef = (catalogSession{s.row, "main"}).ref()
	}
	if m.ModifiedAt.IsZero() {
		m.ModifiedAt = info.ModTime()
	}
	return m
}

func stateAt(ctx context.Context, root *os.Root, path string) sessionState {
	var s sessionState
	if b, err := readSmall(ctx, root, path+"/state.json"); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func kimiTime(n int64) time.Time {
	switch {
	case n <= 0:
		return time.Time{}
	case n >= 1e11:
		return time.UnixMilli(n)
	default:
		return time.Unix(n, 0)
	}
}

func (r *SessionRepository) List(ctx context.Context) ([]entity.SessionMetadata, error) {
	root, err := r.openHome(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	index, err := r.index(ctx, root)
	if err != nil {
		return nil, err
	}
	var sessions []entity.SessionMetadata
	for _, row := range index {
		if err := ctx.Err(); err != nil {
			return sessions, err
		}
		state := stateAt(ctx, root, row.Dir)
		main := catalogSession{row, "main"}
		meta, _, ok := main.catalogMetadata(ctx, root, state)
		if !ok {
			continue
		}
		sessions = append(sessions, meta)
		agents, _ := fs.ReadDir(root.FS(), row.Dir+"/agents")
		for _, a := range agents {
			if a.IsDir() && a.Name() != "main" && validAgent(a.Name()) {
				s := catalogSession{row, a.Name()}
				if info, e := root.Lstat(s.wire()); e == nil && info.Mode().IsRegular() && info.Size() > 0 {
					sessions = append(sessions, s.metadata(state, info))
				}
			}
		}
	}
	slices.SortFunc(sessions, entity.CompareSessionMetadata)
	return sessions, nil
}

func (s catalogSession) catalogMetadata(ctx context.Context, root *os.Root, state sessionState) (entity.SessionMetadata, fs.FileInfo, bool) {
	info, err := root.Lstat(s.wire())
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return entity.SessionMetadata{}, nil, false
	}
	meta := s.metadata(state, info)
	if meta.Title == "" {
		meta.Title = firstPromptTitle(ctx, root, s.wire())
	}
	return meta, info, meta.Title != ""
}

func firstPromptTitle(ctx context.Context, root *os.Root, wire string) (title string) {
	_, _ = sessionfiles.ReadPrefixLines(ctx, root, wire, 128<<10, func(line []byte, _ bool) (bool, error) {
		if entry, _ := wireEntry(line); entry.Role == "user" && entry.Text != "" {
			title = strings.TrimSpace(entry.Text)
			return false, nil
		}
		return true, nil
	})
	return title
}

func findSession(index map[string]indexRow, id string) (catalogSession, bool) {
	parent, agent, child := strings.Cut(id, "/")
	if !child {
		agent = "main"
	} else if agent == "main" {
		return catalogSession{}, false
	}
	row, ok := index[parent]
	return catalogSession{row, agent}, ok && validAgent(agent)
}

func (r *SessionRepository) Get(ctx context.Context, id string) (entity.SessionInspection, error) {
	s, e := r.Refresh(ctx, id, "")
	if e != nil {
		return entity.SessionInspection{}, e
	}
	return *s, nil
}

func (r *SessionRepository) Refresh(ctx context.Context, id, previous string) (*entity.SessionInspection, error) {
	root, err := r.openHome(ctx)
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, ports.ErrSessionNotFound
	}
	defer root.Close()
	// The previous revision can short-circuit an unchanged live preview without rereading the index.
	if path, _, ok := strings.Cut(previous, "\x00"); ok {
		parent, agent, child := strings.Cut(id, "/")
		if !child {
			agent = "main"
		}
		dir, valid := strings.CutSuffix(path, "/agents/"+agent+"/wire.jsonl")
		if _, confined := sessionDir(r.home, dir, parent); valid && confined && validAgent(agent) {
			if info, e := root.Lstat(path); e == nil && info.Mode().IsRegular() && revision(path, info) == previous {
				return nil, nil
			}
		}
	}
	index, err := r.index(ctx, root)
	if err != nil {
		return nil, err
	}
	s, ok := findSession(index, id)
	if !ok {
		return nil, ports.ErrSessionNotFound
	}
	var entries []entity.SessionEntry
	info, err := readWire(ctx, root, s.wire(), func(e entity.SessionEntry) bool { entries = append(entries, e); return true })
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ports.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	meta := s.metadata(stateAt(ctx, root, s.row.Dir), info)
	for _, e := range entries {
		if e.Timestamp.After(meta.ModifiedAt) {
			meta.ModifiedAt = e.Timestamp
		}
	}
	return &entity.SessionInspection{Metadata: meta, Entries: entries, Revision: revision(s.wire(), info)}, nil
}

func revision(path string, info fs.FileInfo) string {
	return fmt.Sprintf("%s\x00%d:%d", path, info.Size(), info.ModTime().UnixNano())
}

func (r *SessionRepository) MatchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	root, err := r.openHome(ctx)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	index, err := r.index(ctx, root)
	if err != nil {
		return nil, err
	}
	var hits []string
	var failures error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return hits, errors.Join(failures, err)
		}
		s, ok := findSession(index, id)
		if !ok {
			continue
		}
		_, err := readWire(ctx, root, s.wire(), func(e entity.SessionEntry) bool {
			if match(e) {
				hits = append(hits, id)
				return false
			}
			return true
		})
		if !errors.Is(err, fs.ErrNotExist) {
			failures = errors.Join(failures, err)
		}
	}
	return hits, failures
}
