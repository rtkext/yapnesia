// Package indexfeed shares infrastructure helpers for provider index streams.
package indexfeed

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"yapnesia/internal/domain/entity"
)

// Scope gives a configured provider store a stable identity without exposing its path.
func Scope(source entity.SessionSource, path string) entity.SessionIndexScope {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	digest := sha256.Sum256([]byte(filepath.Clean(path)))
	return entity.SessionIndexScope{Source: source, StoreID: hex.EncodeToString(digest[:])}
}

type cursorEnvelope[T any] struct {
	Version    int                           `json:"v"`
	Scope      entity.SessionIndexScope      `json:"s"`
	Projection entity.SessionIndexProjection `json:"p"`
	Payload    T                             `json:"d"`
}

func EncodeCursor[T any](scope entity.SessionIndexScope, projection entity.SessionIndexProjection, payload T) (entity.SessionIndexCursor, error) {
	raw, err := json.Marshal(cursorEnvelope[T]{Version: 1, Scope: scope, Projection: projection, Payload: payload})
	return entity.SessionIndexCursor(raw), err
}

func DecodeCursor[T any](cursor entity.SessionIndexCursor, scope entity.SessionIndexScope, projection entity.SessionIndexProjection) (T, error) {
	var zero T
	if cursor == "" {
		return zero, nil
	}
	var envelope cursorEnvelope[T]
	if err := json.Unmarshal([]byte(cursor), &envelope); err != nil {
		return zero, fmt.Errorf("invalid session index cursor: %w", err)
	}
	if envelope.Version != 1 || envelope.Scope != scope || envelope.Projection != projection {
		return zero, errors.New("session index cursor belongs to a different stream")
	}
	return envelope.Payload, nil
}
