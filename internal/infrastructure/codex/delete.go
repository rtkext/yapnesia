package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"

	"github.com/BurntSushi/toml"
	"github.com/google/uuid"
)

func (r *SessionRepository) DeleteSession(ctx context.Context, id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || parsed.String() != id {
		return errors.New("Codex deletion requires a native session UUID")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	home, err := filepath.Abs(r.home)
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(home)
	if errors.Is(err, os.ErrNotExist) {
		return ports.ErrSessionNotFound
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	stableHome := func() bool {
		current, err := os.Stat(home)
		return err == nil && os.SameFile(info, current)
	}
	if err := verifyDeleteSQLiteHome(root, home); err != nil {
		return err
	}
	before, err := readDeleteRollouts(ctx, root)
	if err != nil {
		return fmt.Errorf("verify Codex session %s: %w", id, err)
	}
	found := false
	children := make(map[string][]string)
	for _, file := range before {
		if strings.EqualFold(file.filenameID, id) {
			if file.metadata.Ref.ID != id {
				return errors.New("could not verify Codex session identity")
			}
			found = true
		}
		if strings.EqualFold(file.metadata.Ref.ID, id) && file.nonMain {
			return errors.New("Codex deletion requires a main session")
		}
		if parent := file.metadata.ParentRef.ID; parent != "" {
			children[strings.ToLower(parent)] = append(children[strings.ToLower(parent)], strings.ToLower(file.metadata.Ref.ID))
		}
	}
	if !found {
		return ports.ErrSessionNotFound
	}
	expectedGone := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		for _, child := range children[queue[0]] {
			if !expectedGone[child] {
				expectedGone[child] = true
				queue = append(queue, child)
			}
		}
		queue = queue[1:]
	}
	if !stableHome() {
		return errors.New("Codex home changed before deletion")
	}
	if err := deleteAppServerThread(ctx, r.binary, home, id); err != nil {
		return err
	}
	after, err := readDeleteRollouts(ctx, root)
	if err != nil {
		return fmt.Errorf("could not verify Codex session removal: %w", err)
	}
	for _, file := range after {
		if expectedGone[strings.ToLower(file.metadata.Ref.ID)] || expectedGone[strings.ToLower(file.metadata.ParentRef.ID)] ||
			expectedGone[strings.ToLower(file.filenameID)] {
			return errors.New("Codex session or spawned history remains after deletion")
		}
	}
	if !stableHome() {
		return errors.New("Codex home changed; could not verify session removal")
	}
	return nil
}

func verifyDeleteSQLiteHome(root *os.Root, home string) error {
	var config struct {
		SQLiteHome string `toml:"sqlite_home"`
	}
	file, info, err := sessionfiles.OpenRegular(root, "config.toml")
	if err == nil {
		defer file.Close()
		const maxConfigBytes = 1 << 20
		if info.Size() > maxConfigBytes {
			return errors.New("could not verify Codex SQLite configuration")
		}
		if _, err := toml.NewDecoder(io.LimitReader(file, maxConfigBytes)).Decode(&config); err != nil {
			return errors.New("could not verify Codex SQLite configuration")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not verify Codex SQLite configuration")
	}
	if !isDeleteSQLiteHome(os.Getenv("CODEX_SQLITE_HOME"), home) || !isDeleteSQLiteHome(config.SQLiteHome, home) {
		return errors.New("Codex session deletion requires SQLite state in CODEX_HOME")
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		base, suffix, sqlite := strings.Cut(entry.Name(), ".sqlite")
		if !sqlite || (!strings.HasPrefix(base, "state_") && !strings.HasPrefix(base, "logs_")) {
			continue
		}
		switch suffix {
		case "", "-wal", "-shm", "-journal":
			if !entry.Type().IsRegular() {
				return errors.New("Codex SQLite files must not be redirected outside CODEX_HOME")
			}
		}
	}
	return nil
}

func isDeleteSQLiteHome(path, home string) bool {
	if strings.TrimSpace(path) == "" {
		return true
	}
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == home
}

func deleteAppServerThread(ctx context.Context, executable, home, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "app-server", "--listen", "stdio://",
		"-c", `experimental_thread_store={type="local"}`,
		"-c", "sqlite_home="+strconv.Quote(home),
		"-c", "analytics.enabled=false", "--disable", "plugins")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "CODEX_INTERNAL_APP_SERVER_REMOTE_CONTROL_DISABLED=1")
	return withAppServer(ctx, cmd, home, func(stdin io.Writer, scanner *bufio.Scanner) error {
		// Use explicit gateway OAuth so startup cannot initiate browser authorization.
		const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"yapnesia","version":"0.1.0"},"capabilities":{"explicitGatewayOauth":true}}}` + "\n"
		if _, err := io.WriteString(stdin, initialize); err != nil {
			return errors.New("Codex app-server did not initialize")
		}
		if reply := readAppServerReply(scanner, 1); reply.Result == nil || string(reply.Result) == "null" || reply.Error != nil {
			return errors.New("Codex app-server did not initialize")
		}
		const requirementsRequest = appServerInitialized + `{"id":2,"method":"configRequirements/read"}` + "\n"
		if _, err := io.WriteString(stdin, requirementsRequest); err != nil {
			return errors.New("could not verify Codex SQLite requirements")
		}
		requirementsReply := readAppServerReply(scanner, 2)
		var config struct{ Requirements json.RawMessage }
		var requirements struct{ SQLiteHome string }
		if requirementsReply.Error != nil || json.Unmarshal(requirementsReply.Result, &config) != nil ||
			config.Requirements == nil || json.Unmarshal(config.Requirements, &requirements) != nil ||
			!isDeleteSQLiteHome(requirements.SQLiteHome, home) {
			return errors.New("could not verify Codex SQLite requirements for local deletion")
		}
		request := `{"jsonrpc":"2.0","id":3,"method":"thread/delete","params":{"threadId":` + strconv.Quote(id) + `}}` + "\n"
		if _, err := io.WriteString(stdin, request); err != nil {
			return errors.New("Codex did not confirm session deletion; check session history before retrying")
		}
		reply := readAppServerReply(scanner, 3)
		if reply.Error != nil {
			var rpcErr struct{ Code int }
			if json.Unmarshal(reply.Error, &rpcErr) == nil && rpcErr.Code == -32601 {
				return errors.New("Codex app-server does not support session deletion; update Codex")
			}
			return errors.New("Codex rejected session deletion; check session history before retrying")
		}
		var result map[string]json.RawMessage
		if json.Unmarshal(reply.Result, &result) != nil || result == nil || len(result) != 0 {
			return errors.New("Codex did not confirm session deletion; check session history before retrying")
		}
		return nil
	})
}

type deleteRollout struct {
	metadata   entity.SessionMetadata
	filenameID string
	nonMain    bool
}

func readDeleteRollouts(ctx context.Context, root *os.Root) ([]deleteRollout, error) {
	dirs := []string{"sessions", "archived_sessions"}
	for _, dir := range dirs {
		info, err := root.Lstat(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil && !info.IsDir() {
			return nil, fmt.Errorf("Codex %s is not a regular directory", dir)
		}
	}
	return sessionfiles.Scan(ctx, root, dirs, func(name string) bool {
		return isRollout(strings.TrimSuffix(name, ".zst"))
	}, func(ctx context.Context, path string) (deleteRollout, error) {
		file := deleteRollout{filenameID: deleteRolloutThreadID(filepath.Base(path))}
		_, err := sessionfiles.ReadAvailableLines(ctx, root, path, func(line []byte, terminated bool) (bool, error) {
			record, ok, err := decodeRecord(line, terminated)
			if err != nil || !ok {
				return err == nil, err
			}
			meta, err := record.metadata()
			if err != nil {
				return false, err
			}
			var origin struct {
				Source       json.RawMessage
				ThreadSource json.RawMessage `json:"thread_source"`
				ParentID     string          `json:"parent_thread_id"`
			}
			if err := decodePayload(record, &origin); err != nil {
				return false, errors.New("could not verify Codex session origin")
			}
			var source map[string]json.RawMessage
			_ = json.Unmarshal(origin.Source, &source)
			file.metadata = meta
			file.nonMain = meta.IsSubagent || origin.ParentID != "" || source["internal"] != nil ||
				string(origin.ThreadSource) == `"guardian_review"` || string(origin.ThreadSource) == `"memory_consolidation"`
			return false, nil
		})
		if err == nil && file.metadata.Ref.ID == "" {
			err = errors.New("could not verify Codex session identity")
		}
		return file, err
	})
}

func deleteRolloutThreadID(name string) string {
	const prefix = len("rollout-2006-01-02T15-04-05-")
	if len(name) <= prefix || name[prefix-1] != '-' {
		return ""
	}
	if _, err := time.Parse("2006-01-02T15-04-05", name[len("rollout-"):prefix-1]); err != nil {
		return ""
	}
	ids := strings.TrimSuffix(strings.TrimSuffix(name[prefix:], ".zst"), ".jsonl")
	threadID, rolloutID, reverted := strings.Cut(ids, "_")
	if reverted && uuid.Validate(rolloutID) != nil {
		return ""
	}
	return threadID
}
