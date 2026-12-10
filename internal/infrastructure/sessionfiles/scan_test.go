package sessionfiles_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func TestScanBoundsConcurrencyAndVisitsMatchesOnce(t *testing.T) {
	const limit = 8
	prev := runtime.GOMAXPROCS(limit + 2)
	defer runtime.GOMAXPROCS(prev)
	root, expected := scanFixture(t, 32)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{}, len(expected))
	release := make(chan struct{})
	var active atomic.Int32
	type result struct {
		paths []string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		paths, err := sessionfiles.Scan(ctx, root, []string{"logs"}, isLog, func(ctx context.Context, path string) (string, error) {
			inflight := active.Add(1)
			defer active.Add(-1)
			if inflight > limit {
				return "", fmt.Errorf("scan admitted %d concurrent reads, maximum %d", inflight, limit)
			}
			started <- struct{}{}
			select {
			case <-release:
				return path, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		done <- result{paths, err}
	}()
	for range limit {
		select {
		case <-started:
		case result := <-done:
			t.Fatalf("scan ended before concurrent reads started: %v", result.err)
		case <-ctx.Done():
			t.Fatal("scan did not start concurrent reads")
		}
	}
	close(release)

	select {
	case result := <-done:
		slices.Sort(result.paths)
		if result.err != nil || !slices.Equal(result.paths, expected) {
			t.Fatalf("scan = %v, %v; want %v", result.paths, result.err, expected)
		}
	case <-ctx.Done():
		t.Fatal("scan did not finish")
	}
}

func TestScanPropagatesCancellationAndReaderErrors(t *testing.T) {
	root, _ := scanFixture(t, 16)
	t.Run("cancel during read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err := sessionfiles.Scan(ctx, root, []string{"logs"}, isLog, func(_ context.Context, path string) (string, error) {
			cancel()
			return path, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("scan canceled by caller = %v", err)
		}
	})
	t.Run("reader failure", func(t *testing.T) {
		failure := errors.New("file read failed")
		_, err := sessionfiles.Scan(t.Context(), root, []string{"logs"}, isLog, func(context.Context, string) (string, error) {
			return "", failure
		})
		if !errors.Is(err, failure) {
			t.Fatalf("scan = %v, want reader error", err)
		}
	})
}

func isLog(name string) bool { return strings.HasSuffix(name, ".jsonl") }

func scanFixture(t *testing.T, count int) (*os.Root, []string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "logs", "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i := range count {
		path := fmt.Sprintf("logs/nested/%04d.jsonl", i)
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(path)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	if err := os.WriteFile(filepath.Join(dir, "logs", "ignored.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, paths
}
