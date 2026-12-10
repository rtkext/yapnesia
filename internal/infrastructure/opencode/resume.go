package opencode

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
)

func (r *SessionRepository) ResumeCommand(id string) (entity.ResumeCommand, error) {
	command := entity.ResumeCommand{Executable: cmp.Or(r.binary, "opencode"), Args: []string{"--session", id}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	db, schema, err := r.openHistory(ctx)
	if err != nil {
		return entity.ResumeCommand{}, err
	}
	switch {
	case schema == sqliteLegacy:
		if !legacyID(id) {
			return entity.ResumeCommand{}, ports.ErrSessionNotFound
		}
		root, err := (legacyHistory{path: r.legacyRoot}).open(ctx)
		if err != nil {
			return entity.ResumeCommand{}, err
		}
		if root == nil {
			return entity.ResumeCommand{}, ports.ErrSessionNotFound
		}
		defer root.Close()
		sessions, err := readLegacySessions(ctx, root, id)
		if err != nil {
			return entity.ResumeCommand{}, err
		}
		if _, ok := sessions[id]; !ok {
			return entity.ResumeCommand{}, ports.ErrSessionNotFound
		}
	case db != nil:
		defer db.Close()
		table := "session_v2"
		if schema == sqliteV1 {
			table = "session"
		}
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE id=?)", id).Scan(&exists); err != nil {
			return entity.ResumeCommand{}, err
		}
		if !exists {
			return entity.ResumeCommand{}, ports.ErrSessionNotFound
		}
	default:
		return entity.ResumeCommand{}, ports.ErrSessionNotFound
	}
	dbOverride, dataHome := os.Getenv("OPENCODE_DB"), os.Getenv("XDG_DATA_HOME")
	if r.overrideSessions {
		dataHome = r.dataHome
		if schema == sqliteLegacy && dataHome == "" {
			return entity.ResumeCommand{}, errors.New("OpenCode JSON history can only resume from the native opencode data directory")
		}
		if schema == sqliteLegacy && dbOverride != "" {
			command.Env = append(command.Env, "OPENCODE_DB=")
		}
	}
	if (schema == sqliteLegacy || schema == sqliteV1) && dataHome != "" {
		path, err := filepath.Abs(dataHome)
		if err != nil {
			return entity.ResumeCommand{}, err
		}
		command.Env = append(command.Env, "XDG_DATA_HOME="+path)
	}
	if schema != sqliteLegacy && (schema == sqliteV2 || r.overrideSessions || dbOverride != "") {
		path, err := filepath.Abs(r.path)
		if err != nil {
			return entity.ResumeCommand{}, err
		}
		if schema == sqliteV2 {
			// A shared V2 service may have been started with a different database.
			command.Args = append(command.Args, "--standalone")
		}
		command.Env = append(command.Env, "OPENCODE_DB="+path)
	}
	return command, nil
}
