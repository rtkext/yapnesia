package antigravity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Repository struct {
	source        entity.SessionSource
	home, cliHome string
	binary        string
	customHistory bool
}

func NewRepository(source entity.SessionSource, home, cliHome string) *Repository {
	return &Repository{source: source, home: home, cliHome: cliHome, binary: "agy"}
}

func (r *Repository) Source() entity.SessionSource { return r.source }

func validSessionID(id string) bool { return len(id) == 36 && uuid.Validate(id) == nil }

const catalogFile = "conversation_summaries.db"

const selectSummaries = `SELECT conversation_id, coalesce(title,''), CAST(coalesce(last_modified_time,'') AS TEXT),
	coalesce(workspace_uris,''), coalesce(parent_conversation_id,''), coalesce(nesting_depth,0)
	FROM conversation_summaries`

type summary struct {
	id, title, modified, workspace, parent string
	depth                                  int
}

func (s *summary) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&s.id, &s.title, &s.modified, &s.workspace, &s.parent, &s.depth)
}

type artifact struct {
	path       string
	info       fs.FileInfo
	transcript bool
}

type catalogEntry struct {
	metadata entity.SessionMetadata
	artifact artifact
	revision string
}

func regularFile(root *os.Root, path string) (fs.FileInfo, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	return info, nil
}

func localArtifact(root *os.Root, id string) (artifact, error) {
	for _, name := range []string{"transcript.jsonl", "transcript_full.jsonl"} {
		path := filepath.Join("brain", id, ".system_generated", "logs", name)
		info, err := regularFile(root, path)
		if err != nil || info != nil {
			return artifact{path: path, info: info, transcript: true}, err
		}
	}
	path := filepath.Join("conversations", id+".db")
	info, err := regularFile(root, path)
	return artifact{path: path, info: info}, err
}

func (r *Repository) entry(ctx context.Context, c *catalog, s summary) (catalogEntry, bool, error) {
	if err := ctx.Err(); err != nil || !validSessionID(s.id) {
		return catalogEntry{}, false, err
	}
	a, err := localArtifact(c.root, s.id)
	if err != nil || a.info == nil {
		return catalogEntry{}, false, err
	}
	if c.cli != nil && c.cli.hasHistory(ctx, s.id) {
		return catalogEntry{}, false, nil
	}
	m := entity.SessionMetadata{
		Ref:        entity.SessionRef{Source: r.source, ID: s.id},
		Title:      strings.Join(strings.Fields(s.title), " "),
		ModifiedAt: parseCatalogTime(s.modified),
		CWD:        workspacePath(s.workspace),
		SizeBytes:  a.info.Size(),
		IsSubagent: s.depth > 0 || (s.parent != "" && s.parent != s.id),
	}
	if s.parent != s.id && validSessionID(s.parent) {
		m.ParentRef = entity.SessionRef{Source: r.source, ID: s.parent}
	}
	if m.ModifiedAt.IsZero() {
		m.ModifiedAt = a.info.ModTime()
	}
	if m.Title == "" && a.transcript {
		m.Title, err = firstUserTitle(ctx, c.root, a.path)
	}
	// Include summary fields as they can change without rewriting the transcript.
	revision := sha256.Sum256(fmt.Appendf(nil, "%q|%q|%q|%q|%d|%q|%q|%d|%d",
		s.id, m.Title, s.modified, s.parent, s.depth, m.CWD, a.path, m.SizeBytes, a.info.ModTime().UnixNano()))
	return catalogEntry{metadata: m, artifact: a, revision: fmt.Sprintf("%x", revision)}, true, err
}

// Desktop summaries may mirror CLI rows, but a leftover CLI artifact alone isn't a catalog entry.
func (c *catalog) hasHistory(ctx context.Context, id string) bool {
	a, err := localArtifact(c.root, id)
	if err != nil || a.info == nil {
		return false
	}
	var exists bool
	err = c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_summaries WHERE conversation_id = ?)`, id).Scan(&exists)
	return err == nil && exists
}

func parseCatalogTime(value string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", time.DateTime} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func workspacePath(raw string) string {
	var uris []string
	if json.Unmarshal([]byte(raw), &uris) != nil {
		return ""
	}
	var path string
	for _, uri := range uris {
		u, err := url.Parse(uri)
		if err != nil || u.Scheme != "file" || u.Opaque != "" || u.User != nil ||
			(u.Host != "" && !strings.EqualFold(u.Host, "localhost")) || u.RawQuery != "" ||
			u.Fragment != "" || strings.ContainsFunc(u.Path, unicode.IsControl) {
			continue
		}
		candidate := filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" && len(u.Path) >= 4 && u.Path[0] == '/' && u.Path[2:4] == ":/" {
			candidate = filepath.FromSlash(u.Path[1:])
		}
		if !filepath.IsAbs(candidate) {
			continue
		}
		candidate = filepath.Clean(candidate)
		if path != "" && path != candidate {
			return "" // A multi-root workspace does not establish one resume directory.
		}
		path = candidate
	}
	return path
}

func (r *Repository) List(ctx context.Context) ([]entity.SessionMetadata, error) {
	c, err := r.openCatalog(ctx)
	if err != nil || c == nil {
		return nil, err
	}
	defer c.close()
	rows, err := c.db.QueryContext(ctx, selectSummaries+" WHERE conversation_id IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []entity.SessionMetadata
	var readErr error
	for rows.Next() {
		var s summary
		if err := s.scan(rows); err != nil {
			return result, errors.Join(readErr, err)
		}
		e, found, err := r.entry(ctx, c, s)
		readErr = errors.Join(readErr, err)
		if found {
			result = append(result, e.metadata)
		}
	}
	slices.SortFunc(result, entity.CompareSessionMetadata)
	return result, errors.Join(readErr, rows.Err(), ctx.Err())
}

func (r *Repository) lookup(ctx context.Context, c *catalog, id string) (catalogEntry, error) {
	if c == nil || !validSessionID(id) {
		return catalogEntry{}, ports.ErrSessionNotFound
	}
	var s summary
	err := s.scan(c.db.QueryRowContext(ctx, selectSummaries+" WHERE conversation_id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return catalogEntry{}, ports.ErrSessionNotFound
	}
	if err != nil {
		return catalogEntry{}, err
	}
	e, found, err := r.entry(ctx, c, s)
	if !found && err == nil {
		err = ports.ErrSessionNotFound
	}
	return e, err
}

func inspect(ctx context.Context, c *catalog, e catalogEntry, requireComplete bool) (entity.SessionInspection, error) {
	result := entity.SessionInspection{Metadata: e.metadata, Revision: e.revision}
	if !e.artifact.transcript {
		return result, ctx.Err()
	}
	info, err := readTranscript(ctx, c.root, e.artifact.path, func(entry entity.SessionEntry) bool {
		result.Entries = append(result.Entries, entry)
		return true
	})
	if err == nil && requireComplete && info.IncompleteTail {
		err = errors.New("Antigravity transcript ends inside a record")
	}
	if err == nil && !sameFileVersion(info.FileInfo, e.artifact.info) {
		err = errors.New("Antigravity transcript changed while opening")
	}
	result.Metadata.StartedAt = info.StartedAt
	result.Metadata.Model = info.Model
	return result, errors.Join(err, ctx.Err())
}

func (r *Repository) Get(ctx context.Context, id string) (entity.SessionInspection, error) {
	result, err := r.Refresh(ctx, id, "")
	if result == nil {
		return entity.SessionInspection{}, err
	}
	return *result, err
}

func (r *Repository) Refresh(ctx context.Context, id, revision string) (*entity.SessionInspection, error) {
	c, err := r.openCatalog(ctx)
	if err != nil {
		return nil, err
	}
	if c != nil {
		defer c.close()
	}
	e, err := r.lookup(ctx, c, id)
	if err != nil || e.revision == revision {
		return nil, err
	}
	result, err := inspect(ctx, c, e, false)
	return &result, err
}

func (r *Repository) MatchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	c, err := r.openCatalog(ctx)
	if err != nil || c == nil {
		return nil, err
	}
	defer c.close()
	var hits []string
	var readErr error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return hits, errors.Join(readErr, err)
		}
		e, err := r.lookup(ctx, c, id)
		if errors.Is(err, ports.ErrSessionNotFound) {
			continue
		}
		if err != nil {
			readErr = errors.Join(readErr, err)
			continue
		}
		if !e.artifact.transcript {
			continue
		}
		found := false
		_, err = readTranscript(ctx, c.root, e.artifact.path, func(entry entity.SessionEntry) bool {
			found = match(entry)
			return !found
		})
		readErr = errors.Join(readErr, err)
		if found {
			hits = append(hits, id)
		}
	}
	return hits, errors.Join(readErr, ctx.Err())
}
