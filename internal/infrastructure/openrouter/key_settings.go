package openrouter

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"yapnesia/internal/application/ports"
	"yapnesia/internal/domain/entity"
	"yapnesia/internal/infrastructure/sessionfiles"
)

const keyFilename = "openrouter.key"
const maxKeyBytes = 4096
const managementPrefix = "type: management\n"
const maxKeyFileBytes = maxKeyBytes + len(managementPrefix)

var errReadKey = errors.New("cannot read saved OpenRouter key")
var errWriteKey = errors.New("cannot write OpenRouter key file")

type keySettings struct {
	path, environment string
}

func (s *keySettings) Status(ctx context.Context) (ports.OpenRouterKeyStatus, error) {
	if err := ctx.Err(); err != nil {
		return ports.OpenRouterKeyStatus{}, err
	}
	_, status, err := s.resolve()
	return status, err
}

func (s *keySettings) resolve() (string, ports.OpenRouterKeyStatus, error) {
	key, kind, err := readSavedKey(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		key, status := s.fallback()
		return key, status, nil
	}
	if err != nil {
		return "", ports.OpenRouterKeyStatus{}, err
	}
	return key, ports.OpenRouterKeyStatus{Kind: kind, Source: ports.OpenRouterKeySaved}, nil
}

func (s *keySettings) fallback() (string, ports.OpenRouterKeyStatus) {
	if s.environment == "" {
		return "", ports.OpenRouterKeyStatus{}
	}
	return s.environment, ports.OpenRouterKeyStatus{Kind: entity.OpenRouterAPIKey, Source: ports.OpenRouterKeyEnvironment}
}

func readSavedKey(path string) (string, entity.OpenRouterKeyKind, error) {
	if path == "" {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", entity.OpenRouterKeyNone, fs.ErrNotExist
		}
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	defer root.Close()
	name := filepath.Base(path)
	// Distinguish an absent override from a symlink with a missing target.
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", entity.OpenRouterKeyNone, fs.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	file, info, err := sessionfiles.OpenRegular(root, name)
	if err != nil {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	defer file.Close()
	if info.Mode().Perm()&0o077 != 0 {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(maxKeyFileBytes)+1))
	if err != nil || len(body) > maxKeyFileBytes {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	key := strings.TrimSpace(string(body))
	kind := entity.OpenRouterAPIKey
	if token, ok := strings.CutPrefix(key, managementPrefix); ok {
		key, kind = token, entity.OpenRouterManagementKey
	}
	if key == "" || len(key) > maxKeyBytes || !validKey(key) {
		return "", entity.OpenRouterKeyNone, errReadKey
	}
	return key, kind, nil
}

func (s *keySettings) Save(ctx context.Context, kind entity.OpenRouterKeyKind, raw string) (ports.OpenRouterKeyStatus, ports.OpenRouterFundsRepository, error) {
	if err := ctx.Err(); err != nil {
		return ports.OpenRouterKeyStatus{}, nil, err
	}
	if kind != entity.OpenRouterAPIKey && kind != entity.OpenRouterManagementKey {
		return ports.OpenRouterKeyStatus{}, nil, errors.New("select an OpenRouter key type")
	}
	key := strings.TrimSpace(raw)
	if len(raw) > maxKeyBytes || !validKey(key) {
		return ports.OpenRouterKeyStatus{}, nil, errors.New("use a single-line OpenRouter key without spaces")
	}
	if s.path == "" {
		return ports.OpenRouterKeyStatus{}, nil, errWriteKey
	}
	if key == "" {
		info, err := os.Lstat(s.path)
		if err == nil && (info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
			err = os.Remove(s.path)
		} else if err == nil {
			err = errWriteKey
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ports.OpenRouterKeyStatus{}, nil, errWriteKey
		}
		key, status := s.fallback()
		return status, newFundsRepository(status.Kind, key), nil
	}
	body := key
	if kind == entity.OpenRouterManagementKey {
		body = managementPrefix + key
	}
	if err := writeSavedKey(ctx, s.path, body); err != nil {
		return ports.OpenRouterKeyStatus{}, nil, err
	}
	return ports.OpenRouterKeyStatus{Kind: kind, Source: ports.OpenRouterKeySaved}, newFundsRepository(kind, key), nil
}

func validKey(key string) bool {
	return !strings.ContainsFunc(key, func(r rune) bool { return r < '!' || r > '~' })
}

func writeSavedKey(ctx context.Context, path, body string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errWriteKey
	}
	file, err := os.CreateTemp(dir, ".openrouter-key-*")
	if err != nil {
		return errWriteKey
	}
	defer os.Remove(file.Name())
	if err = file.Chmod(0o600); err == nil {
		_, err = file.WriteString(body)
	}
	if err == nil {
		err = file.Sync()
	}
	if errors.Join(err, file.Close()) != nil {
		return errWriteKey
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return errWriteKey
	}
	return nil
}
