package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"yapnesia/internal/domain/entity"
)

func (r *SessionRepository) ReadTokenUsage(ctx context.Context, since, until time.Time) (entity.TokenUsageTotals, error) {
	db, schema, err := r.openHistory(ctx)
	if schema == sqliteLegacy {
		return (legacyHistory{path: r.legacyRoot}).readTokenUsage(ctx, since, until)
	}
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()

	first := since.UnixMilli()
	if time.UnixMilli(first).Before(since) {
		first++
	}
	query := tokenUsageV2
	if schema == sqliteV1 {
		query = tokenUsageV1
	}
	rows, err := db.QueryContext(ctx, query, max(1, first), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	totals := make(entity.TokenUsageTotals)
	var invalid int
	for rows.Next() {
		key := entity.TokenUsageKey{Agent: entity.SessionSourceOpenCode}
		var provider string
		var raw []byte
		if err := rows.Scan(&key.Project, &provider, &key.Model, &raw); err != nil {
			return totals, err
		}
		key.Model = usageModel(provider, key.Model)
		count, ok := historicalTokens(raw, schema)
		if !ok || count.Total > math.MaxInt64-totals[key].Total {
			invalid++
			continue
		}
		if count.Total > 0 {
			totals.Add(key, count)
		}
	}
	err = rows.Err()
	if invalid != 0 {
		err = errors.Join(err, fmt.Errorf("skipped %d invalid token records", invalid))
	}
	return totals, err
}

func usageModel(provider, model string) string {
	if provider != "" && model != "" {
		return provider + "/" + model
	}
	return model
}

// Fork copies receive a new message ID with the original sequence appended.
const v2OriginalMessage = `(coalesce(s.fork_session_id,'')='' OR substr(m.id,-length('_'||m.seq))<>('_'||m.seq))`

const tokenUsageV2Candidates = `
	WITH records AS (
		SELECT coalesce(s.directory,'') AS project, m.id, m.type, m.time_created,
			CASE WHEN json_valid(m.data) THEN m.data END AS payload
		FROM session_message m JOIN session_v2 s ON s.id=m.session_id
		WHERE m.type IN ('assistant','compaction')
			AND ` + v2OriginalMessage

const tokenUsageV2Rows = `
	), usage AS (
		SELECT *, CASE
			WHEN json_type(payload,'$.time.completed')='integer' THEN json_extract(payload,'$.time.completed')
			WHEN type='compaction' THEN time_created
		END AS at
		FROM records WHERE json_type(payload,'$.tokens')='object'
	)
`

const tokenUsageV2Columns = `project, coalesce(json_extract(payload,'$.model.providerID'),''),
	coalesce(json_extract(payload,'$.model.id'),''), json_extract(payload,'$.tokens')`

const tokenUsageV2 = tokenUsageV2Candidates + tokenUsageV2Rows +
	`SELECT ` + tokenUsageV2Columns + ` FROM usage WHERE at BETWEEN ? AND ?`

const tokenUsageV1Candidates = `
	WITH messages AS (
		SELECT m.id, m.session_id, coalesce(s.directory,'') AS project,
			CASE WHEN json_valid(m.data) THEN m.data END AS payload
		FROM message m JOIN session s ON s.id=m.session_id
		-- V1 fork copies preserve the original message time, but the parts may get new timestamps.
		WHERE m.time_created>=s.time_created`

const tokenUsageV1Parts = `
	), counters AS (
		SELECT m.session_id, m.id, p.id AS part_id, m.project, m.payload, p.time_created AS step_at,
			CASE WHEN json_type(m.payload,'$.time.completed')='integer'
				THEN json_extract(m.payload,'$.time.completed') END AS completed,
			json_extract(coalesce(p.data,m.payload),'$.tokens') AS tokens
		FROM messages m
		LEFT JOIN part p ON p.message_id=m.id AND p.session_id=m.session_id
			AND CASE WHEN json_valid(p.data) THEN json_extract(p.data,'$.type')='step-finish'
				AND json_type(p.data,'$.tokens')='object' END
		WHERE json_extract(m.payload,'$.role')='assistant'
			AND json_type(coalesce(p.data,m.payload),'$.tokens')='object'
	), usage AS (
		SELECT *, CASE
			-- Migrating from the original JSON store could stamp old parts with the migration time.
			WHEN step_at>0 AND completed>0 THEN min(step_at,completed)
			WHEN step_at>0 THEN step_at
			ELSE completed
		END AS at FROM counters
	)
`

const tokenUsageV1Rows = tokenUsageV1Candidates + tokenUsageV1Parts
const tokenUsageV1Columns = `project, coalesce(json_extract(payload,'$.providerID'),''),
	coalesce(json_extract(payload,'$.modelID'),''), tokens`

const tokenUsageV1 = tokenUsageV1Rows + `SELECT ` + tokenUsageV1Columns + ` FROM usage WHERE at BETWEEN ? AND ?`

func historicalTokens(raw []byte, schema sqliteSchema) (entity.TokenUsage, bool) {
	var tokens struct {
		Input, Output, Reasoning, Total *int64
		Cache                           struct{ Read, Write *int64 }
	}
	var result entity.TokenUsage
	if json.Unmarshal(raw, &tokens) != nil {
		return result, false
	}
	for _, field := range []*int64{tokens.Input, tokens.Output, tokens.Cache.Read, tokens.Cache.Write} {
		if field == nil {
			continue
		}
		if *field < 0 || *field > math.MaxInt64-result.Total {
			return entity.TokenUsage{}, false
		}
		result.Total += *field
	}
	reasoning := int64(0)
	if tokens.Reasoning != nil {
		reasoning = *tokens.Reasoning
	}
	if reasoning < 0 || reasoning > math.MaxInt64-result.Total {
		return entity.TokenUsage{}, false
	}
	// In older V1 payloads output can already include reasoning.
	if schema == sqliteV1 && tokens.Total != nil && *tokens.Total >= result.Total {
		result.Total = *tokens.Total
	} else {
		result.Total += reasoning
	}
	if tokens.Input != nil && tokens.Cache.Read != nil && tokens.Cache.Write != nil {
		result.CacheableInput = *tokens.Input + *tokens.Cache.Read + *tokens.Cache.Write
		result.CachedInput = *tokens.Cache.Read
	}
	return result, true
}
