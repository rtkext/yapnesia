package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"yapnesia/internal/domain/entity"
)

func (r *SessionRepository) LastPromptAt(ctx context.Context) time.Time {
	db, schema, err := r.openHistory(ctx)
	if err != nil {
		return time.Time{}
	}
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).lastPromptAt(ctx)
	}
	if db == nil {
		return time.Time{}
	}
	defer db.Close()
	if schema == sqliteV1 {
		return lastV1PromptAt(ctx, db)
	}
	rows, err := db.QueryContext(ctx, `
		SELECT m.time_created,m.data
		FROM session_message m JOIN session_v2 s ON s.id=m.session_id
		WHERE m.type='user' AND `+v2OriginalMessage+` ORDER BY m.time_created DESC`)
	if err != nil {
		return time.Time{}
	}
	defer rows.Close()
	for rows.Next() {
		var epoch int64
		var raw []byte
		var prompt struct {
			Text  string
			Files []json.RawMessage
		}
		if rows.Scan(&epoch, &raw) != nil {
			return time.Time{}
		}
		if json.Unmarshal(raw, &prompt) == nil && (cleanPrompt(prompt.Text) != "" || len(prompt.Files) != 0) {
			return millis(epoch)
		}
	}
	return time.Time{}
}

func lastV1PromptAt(ctx context.Context, db *sql.DB) time.Time {
	rows, err := db.QueryContext(ctx, `
		SELECT m.time_created,p.data
		FROM message m JOIN session s ON s.id=m.session_id
		JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
		WHERE m.time_created>=s.time_created
			AND json_extract(CASE WHEN json_valid(m.data) THEN m.data END,'$.role')='user'
			AND json_extract(CASE WHEN json_valid(p.data) THEN p.data END,'$.type')='text'
		ORDER BY m.time_created DESC`)
	if err != nil {
		return time.Time{}
	}
	defer rows.Close()
	for rows.Next() {
		var epoch int64
		var raw []byte
		if rows.Scan(&epoch, &raw) != nil {
			return time.Time{}
		}
		if v1PromptText(raw) != "" {
			return millis(epoch)
		}
	}
	return time.Time{}
}

func (r *SessionRepository) RecentSessionUsage(ctx context.Context, since, now time.Time) ([]entity.SessionUsage, error) {
	db, schema, err := r.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).recentSessionUsage(ctx, since, now)
	}
	if db == nil {
		return nil, nil
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	first, last := since.UnixMilli(), now.UnixMilli()
	table, columns, title, visible := "session_v2", sessionColumns, titleSelect, hasTranscript
	usageQuery := recentV2Tokens
	usageArgs := []any{first, last, first}
	countTokens := freshTokens
	if schema == sqliteV1 {
		if time.UnixMilli(first).Before(since) {
			first++
		}
		table, columns, title, visible = "session", v1SessionColumns, v1TitleSelect, v1HasTranscript
		usageQuery = tokenUsageV1Rows + `SELECT u.session_id,u.at,u.tokens FROM usage u JOIN session s ON s.id=u.session_id
			WHERE s.time_updated BETWEEN ?1 AND ?2 AND u.at BETWEEN ?1 AND ?2`
		usageArgs = []any{max(1, first), last}
		countTokens = freshV1Tokens
	}
	metadata, err := tx.QueryContext(ctx, "SELECT "+columns+
		", coalesce((SELECT "+title+" FROM "+table+" s WHERE s.id=child.parent_id),'') "+
		"FROM "+table+" s JOIN "+table+" child ON s.id=child.id WHERE s.time_updated BETWEEN ? AND ? AND "+visible+
		" ORDER BY s.time_updated DESC,s.id", first, last)
	if err != nil {
		return nil, err
	}
	var out []entity.SessionUsage
	byID := make(map[string]int)
	for metadata.Next() {
		var row sessionRow
		var parentTitle string
		if err := row.scan(metadata, &parentTitle); err != nil {
			metadata.Close()
			return out, err
		}
		byID[row.id] = len(out)
		out = append(out, entity.SessionUsage{Session: row.metadata(), ParentTitle: cleanPrompt(parentTitle)})
	}
	err = metadata.Err()
	metadata.Close()
	if err != nil || len(out) == 0 {
		return out, err
	}
	if schema == sqliteV1 {
		titles := make(map[string]string)
		title := func(id string) (string, error) {
			if title, ok := titles[id]; ok {
				return title, nil
			}
			title, err := firstV1Title(ctx, tx, id)
			titles[id] = title
			return title, err
		}
		for i := range out {
			row := &out[i]
			if row.Session.Title == "" {
				row.Session.Title, err = title(row.Session.Ref.ID)
				if err != nil {
					return out, err
				}
			}
			if row.ParentTitle == "" && row.Session.ParentRef.ID != "" {
				row.ParentTitle, err = title(row.Session.ParentRef.ID)
				if err != nil {
					return out, err
				}
			}
		}
	}

	rows, err := tx.QueryContext(ctx, usageQuery, usageArgs...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	scale := float64(time.Hour) / float64(now.Sub(since))
	for rows.Next() {
		var id string
		var at int64
		var raw []byte
		if err := rows.Scan(&id, &at, &raw); err != nil {
			return out, err
		}
		if at < first || at > last {
			continue
		}
		i, ok := byID[id]
		if !ok {
			continue
		}
		count, known := countTokens(raw)
		if known {
			if out[i].TokensPerHour == nil {
				out[i].TokensPerHour = new(float64)
			}
			*out[i].TokensPerHour += scale * count
		}
	}
	return out, rows.Err()
}

const recentV2Tokens = `
	SELECT m.session_id, json_extract(m.data,'$.time.completed'), json_extract(m.data,'$.tokens')
	FROM session_message m JOIN session_v2 s ON s.id=m.session_id
	WHERE s.time_updated>=? AND s.time_updated<=? AND m.type='assistant' AND m.time_updated>=? AND json_valid(m.data)
		AND json_type(m.data,'$.time.completed')='integer' AND json_type(m.data,'$.tokens')='object'
		AND ` + v2OriginalMessage

func freshV1Tokens(raw []byte) (float64, bool) {
	var tokens struct {
		Input, Output, Reasoning, Total *int64
		Cache                           struct{ Read, Write *int64 }
	}
	if json.Unmarshal(raw, &tokens) != nil {
		return 0, false
	}
	total, ok := historicalTokens(raw, sqliteV1)
	if !ok {
		return 0, false
	}
	// Historical cache metrics require a full input breakdown; the rate can still exclude a known read on its own.
	if tokens.Cache.Read != nil {
		total.Total -= *tokens.Cache.Read
	}
	known := tokens.Input != nil || tokens.Output != nil || tokens.Reasoning != nil ||
		tokens.Cache.Read != nil || tokens.Cache.Write != nil || (tokens.Total != nil && *tokens.Total >= 0)
	return float64(total.Total), known
}

func freshTokens(raw []byte) (float64, bool) {
	var usage struct {
		Input, Output *int64
		Cache         struct{ Read, Write *int64 }
	}
	if json.Unmarshal(raw, &usage) != nil {
		return 0, false
	}
	var total float64
	var known bool
	for _, count := range []*int64{usage.Input, usage.Output, usage.Cache.Write} {
		if count == nil {
			continue
		}
		if *count < 0 {
			return 0, false
		}
		total += float64(*count)
		known = true
	}
	if usage.Cache.Read != nil {
		if *usage.Cache.Read < 0 {
			return 0, false
		}
		known = true
	}
	return total, known
}
