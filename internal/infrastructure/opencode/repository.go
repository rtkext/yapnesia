package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

type SessionRepository struct {
	path, legacyRoot, binary, dataHome string
	overrideSessions                   bool
}

func NewSessionRepository(path string) *SessionRepository {
	return &SessionRepository{path: path, binary: "opencode"}
}

func (*SessionRepository) Source() entity.SessionSource { return entity.SessionSourceOpenCode }

const titleSelect = "coalesce(nullif(s.title,''),(SELECT CASE WHEN json_valid(m.data) THEN json_extract(m.data,'$.text') END FROM session_message m WHERE m.session_id=s.id AND m.type='user' ORDER BY m.seq LIMIT 1),'')"
const sessionColumns = "s.id, coalesce(s.parent_id,''), coalesce(s.directory,''), " + titleSelect + ", coalesce(s.model,''), s.time_created, s.time_updated"
const hasTranscript = "EXISTS (SELECT 1 FROM session_message m WHERE m.session_id=s.id AND m.type IN ('user','assistant'))"

const v1TitleSelect = `coalesce(nullif(s.title,''),(SELECT json_extract(p.data,'$.text')
	FROM message m JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
	WHERE m.session_id=s.id
		AND json_extract(CASE WHEN json_valid(m.data) THEN m.data END,'$.role')='user'
		AND CASE WHEN json_valid(p.data) THEN json_extract(p.data,'$.type')='text'
			AND coalesce(json_extract(p.data,'$.synthetic'),0)=0
			AND coalesce(json_extract(p.data,'$.ignored'),0)=0
			AND length(trim(json_extract(p.data,'$.text')))>0 END
	ORDER BY m.time_created,m.id,p.id LIMIT 1),'')`

const v1SessionColumns = `s.id, coalesce(s.parent_id,''), coalesce(s.directory,''), ` + v1TitleSelect + `,
	coalesce((SELECT json_object('id',coalesce(json_extract(m.data,'$.modelID'),json_extract(m.data,'$.model.modelID')),
		'providerID',coalesce(json_extract(m.data,'$.providerID'),json_extract(m.data,'$.model.providerID')))
		FROM message m WHERE m.session_id=s.id AND CASE WHEN json_valid(m.data) THEN
			json_extract(m.data,'$.role') IN ('user','assistant') AND
			coalesce(json_extract(m.data,'$.modelID'),json_extract(m.data,'$.model.modelID'),'')<>'' END
		ORDER BY m.time_created DESC,m.id DESC LIMIT 1),''), s.time_created, s.time_updated`

const v1HasTranscript = `EXISTS (SELECT 1 FROM message m WHERE m.session_id=s.id
	AND CASE WHEN json_valid(m.data) THEN json_extract(m.data,'$.role') IN ('user','assistant') END)`

type scanner interface{ Scan(...any) error }

type sessionRow struct {
	id, parent, directory, title, rawModel string
	created, updated                       int64
}

func (s *sessionRow) scan(row scanner, extra ...any) error {
	return row.Scan(append([]any{&s.id, &s.parent, &s.directory, &s.title, &s.rawModel, &s.created, &s.updated}, extra...)...)
}

func (s sessionRow) metadata() entity.SessionMetadata {
	meta := entity.SessionMetadata{
		Ref:   entity.SessionRef{Source: entity.SessionSourceOpenCode, ID: s.id},
		Title: strings.Join(strings.Fields(cleanPrompt(s.title)), " "),
		CWD:   s.directory, StartedAt: millis(s.created), ModifiedAt: millis(s.updated),
	}
	if s.parent != "" && s.parent != s.id {
		meta.ParentRef = entity.SessionRef{Source: meta.Ref.Source, ID: s.parent}
		meta.IsSubagent = true
	}
	var model struct{ ProviderID, ID string }
	if json.Unmarshal([]byte(s.rawModel), &model) == nil && model.ID != "" {
		meta.Model = model.ID
		if model.ProviderID != "" {
			meta.Model = model.ProviderID + "/" + model.ID
		}
	}
	return meta
}

func millis(epoch int64) time.Time {
	if epoch <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(epoch)
}

func (r *SessionRepository) List(ctx context.Context) ([]entity.SessionMetadata, error) {
	db, schema, err := r.openHistory(ctx)
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).list(ctx)
	}
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()
	table, columns, visible := "session_v2", sessionColumns, hasTranscript
	if schema == sqliteV1 {
		table, columns, visible = "session", v1SessionColumns, v1HasTranscript
	}
	rows, err := db.QueryContext(ctx, "WITH RECURSIVE visible(id) AS ("+
		"SELECT s.id FROM "+table+" s WHERE "+visible+
		" UNION SELECT s.parent_id FROM "+table+" s JOIN visible v ON v.id=s.id WHERE s.parent_id IS NOT NULL AND s.parent_id<>'') "+
		"SELECT "+columns+" FROM visible v JOIN "+table+" s ON s.id=v.id ORDER BY s.time_updated DESC,s.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entity.SessionMetadata
	for rows.Next() {
		var row sessionRow
		if err := row.scan(rows); err != nil {
			return out, err
		}
		out = append(out, row.metadata())
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if schema == sqliteV1 {
		for i := range out {
			if out[i].Title != "" {
				continue
			}
			title, err := firstV1Title(ctx, db, out[i].Ref.ID)
			if err != nil {
				return out, err
			}
			out[i].Title = title
		}
	}
	return out, nil
}

func (r *SessionRepository) Get(ctx context.Context, id string) (entity.SessionInspection, error) {
	result, err := r.Refresh(ctx, id, "")
	if err != nil {
		return entity.SessionInspection{}, err
	}
	return *result, nil
}

func (r *SessionRepository) Refresh(ctx context.Context, id, previous string) (*entity.SessionInspection, error) {
	db, schema, err := r.openHistory(ctx)
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).refresh(ctx, id, previous)
	}
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, ports.ErrSessionNotFound
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	table, columns := "session_v2", sessionColumns
	if schema == sqliteV1 {
		table, columns = "session", v1SessionColumns
	}
	var row sessionRow
	err = row.scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM "+table+" s WHERE s.id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ports.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	query, partTable, err := transcriptQuery(ctx, tx, schema)
	if err != nil {
		return nil, err
	}
	revision, err := sqliteRevision(ctx, tx, schema, id, row.updated, partTable)
	if err != nil {
		return nil, err
	}
	if previous == revision {
		return nil, nil
	}
	result := entity.SessionInspection{Metadata: row.metadata(), Revision: revision}
	byteSize, err := walkTranscript(ctx, tx, id, query, func(entry entity.SessionEntry) bool {
		result.Entries = append(result.Entries, entry)
		result.Metadata.ModifiedAt = maxTime(result.Metadata.ModifiedAt, entry.Timestamp)
		if schema == sqliteV1 && result.Metadata.Title == "" && entry.Role == "user" {
			result.Metadata.Title = strings.Join(strings.Fields(entry.Text), " ")
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	result.Metadata.SizeBytes = byteSize
	return &result, nil
}

func sqliteRevision(ctx context.Context, q querier, schema sqliteSchema, id string, updated int64, partTable string) (string, error) {
	messageTable := "session_message"
	if schema == sqliteV1 {
		messageTable = "message"
	}
	count := func(table string) (int64, int64, error) {
		var rows, updated int64
		err := q.QueryRowContext(ctx, "SELECT count(*), coalesce(max(time_updated),0) FROM "+table+" WHERE session_id=?", id).Scan(&rows, &updated)
		return rows, updated, err
	}
	messages, lastMessage, err := count(messageTable)
	if err != nil {
		return "", err
	}
	var parts, lastPart int64
	if partTable != "" {
		parts, lastPart, err = count(partTable)
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%d:%s:%d:%d:%d:%d:%d", schema, id, updated, messages, lastMessage, parts, lastPart), nil
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func transcriptQuery(ctx context.Context, q querier, schema sqliteSchema) (query, partTable string, err error) {
	if schema == sqliteV1 {
		return v1Transcript, "part", nil
	}
	var present bool
	err = q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='session_part')").Scan(&present)
	if present {
		return splitTranscript, "session_part", err
	}
	return inlineTranscript, "", err
}

func (r *SessionRepository) MatchTranscripts(ctx context.Context, ids []string, match func(entity.SessionEntry) bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	db, schema, err := r.openHistory(ctx)
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).matchTranscripts(ctx, ids, match)
	}
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()
	query, _, err := transcriptQuery(ctx, db, schema)
	if err != nil {
		return nil, err
	}
	var hits []string
	var failed error
	for _, id := range ids {
		if ctx.Err() != nil {
			return hits, errors.Join(failed, ctx.Err())
		}
		_, err := walkTranscript(ctx, db, id, query, func(entry entity.SessionEntry) bool {
			if match(entry) {
				hits = append(hits, id)
				return false
			}
			return true
		})
		failed = errors.Join(failed, err)
	}
	return hits, failed
}
