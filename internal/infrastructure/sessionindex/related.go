package sessionindex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

var _ ports.SessionRelatedRepository = (*Repository)(nil)

// Keep the expression identical to the catalog_project_activity index.
const relatedCWD = `json_extract(CAST(metadata AS TEXT), '$.CWD')`

func (r *Repository) ReadRelated(ctx context.Context, scopes []entity.SessionIndexScope, ref entity.SessionRef, limit int) ([]entity.RelatedSession, error) {
	scopes = uniqueScopes(scopes)
	if len(scopes) == 0 || ref.ID == "" || limit <= 0 {
		return nil, ctx.Err()
	}
	db, err := r.open(ctx)
	if err != nil {
		return nil, err
	}

	args := []any{ref.Source, ref.ID, entity.RelatedParent, entity.RelatedChild, entity.RelatedProject, limit}
	var configured, projects []string
	for _, scope := range scopes {
		source, store := len(args)+1, len(args)+2
		configured = append(configured, fmt.Sprintf("(?%d, ?%d)", source, store))
		// The global top N cannot need more than the top N projects of a scope.
		projects = append(projects, fmt.Sprintf(`SELECT * FROM (
            SELECT c.source, c.store, c.id, c.activity_sec, c.activity_nsec, ?5, c.metadata
            FROM catalog c
            WHERE c.source=?%d AND c.store=?%d
              AND `+relatedCWD+`=(SELECT cwd FROM anchor WHERE cwd<>'')
              AND NOT EXISTS (
                SELECT 1 FROM anchor a WHERE c.source=a.source AND c.store=a.store AND (
                    c.id=a.id OR (c.id=a.parent_id AND a.parent_source=a.source)
                    OR (c.parent_id=a.id AND c.parent_source=a.source)
                )
              )
            ORDER BY c.activity_sec DESC, c.activity_nsec DESC, c.id LIMIT ?6
        )`, source, store))
		args = append(args, scope.Source, scope.StoreID)
	}

	// Resolve the unscoped selection and read neighbors in one SQLite snapshot.
	query := `WITH configured(source, store) AS (VALUES ` + strings.Join(configured, ", ") + `),
        matches AS (
            SELECT c.source, c.store, c.id, c.parent_source, c.parent_id, ` + relatedCWD + ` AS cwd
            FROM configured s CROSS JOIN catalog c
            WHERE s.source=?1 AND c.source=s.source AND c.store=s.store AND c.id=?2 LIMIT 2
        ),
        anchor AS (SELECT * FROM matches WHERE (SELECT count(*) FROM matches)=1),
        results(source, store, id, activity_sec, activity_nsec, relation, metadata) AS (
            SELECT '', '', '', 0, 0, 0, NULL WHERE (SELECT count(*) FROM matches)>1
            UNION ALL
            SELECT c.source, c.store, c.id, c.activity_sec, c.activity_nsec, ?3, c.metadata
            FROM anchor a JOIN catalog c ON c.source=a.source AND c.store=a.store AND c.id=a.parent_id
            WHERE a.parent_source=a.source AND c.id<>a.id
            UNION ALL
            SELECT * FROM (
                SELECT c.source, c.store, c.id, c.activity_sec, c.activity_nsec, ?4, c.metadata
                FROM anchor a JOIN catalog c ON c.source=a.source AND c.store=a.store
                    AND c.parent_source=a.source AND c.parent_id=a.id
                WHERE c.id<>a.id AND NOT (c.id=a.parent_id AND a.parent_source=a.source)
                ORDER BY c.activity_sec DESC, c.activity_nsec DESC, c.id LIMIT ?6
            )
            UNION ALL ` + strings.Join(projects, " UNION ALL ") + `
        )
        SELECT source, store, relation, metadata FROM results
        ORDER BY relation, activity_sec DESC, activity_nsec DESC, source, id, store LIMIT ?6`
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []entity.RelatedSession
	for rows.Next() {
		var item entity.RelatedSession
		var metadata []byte
		if err := rows.Scan(&item.Scope.Source, &item.Scope.StoreID, &item.Relation, &metadata); err != nil {
			return nil, err
		}
		if item.Relation == 0 {
			return nil, ports.ErrAmbiguousRelatedSession
		}
		if err := json.Unmarshal(metadata, &item.Metadata); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
