package sessionfiles

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sync"
)

// Scan reads matching regular files under the named directories with a bounded
// pool. Results are unordered. A missing directory contributes no files.
func Scan[T any](ctx context.Context, root *os.Root, directories []string, match func(string) bool, read func(context.Context, string) (T, error)) ([]T, error) {
	return scan(ctx, root, directories, match, read, false)
}

// ScanAvailable keeps readable results and reports the first error from an unavailable entry or subtree.
func ScanAvailable[T any](ctx context.Context, root *os.Root, directories []string, match func(string) bool, read func(context.Context, string) (T, error)) ([]T, error) {
	return scan(ctx, root, directories, match, read, true)
}

func scan[T any](ctx context.Context, root *os.Root, directories []string, match func(string) bool, read func(context.Context, string) (T, error), keepPartial bool) ([]T, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	workers := min(runtime.GOMAXPROCS(0), 8)
	jobs := make(chan string, workers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var results []T
	var partialErr error
	recordError := func(err error) {
		if !keepPartial {
			cancel(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if partialErr == nil {
			partialErr = err
		}
	}
	for range workers {
		wg.Go(func() {
			for path := range jobs {
				if ctx.Err() != nil {
					return
				}
				value, err := read(ctx, path)
				if err != nil {
					recordError(err)
					continue
				}
				mu.Lock()
				results = append(results, value)
				mu.Unlock()
			}
		})
	}

	fsys := root.FS()
	for _, dir := range directories {
		if ctx.Err() != nil {
			break
		}
		info, err := root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			recordError(err)
			continue
		}
		if !info.IsDir() {
			continue
		}
		err = fs.WalkDir(fsys, dir, func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				if keepPartial {
					recordError(err)
					return nil
				}
				return err
			}
			if entry.Type().IsRegular() && match(entry.Name()) {
				select {
				case jobs <- path:
				case <-ctx.Done():
					return context.Cause(ctx)
				}
			}
			return nil
		})
		if err != nil {
			recordError(err)
		}
	}

	close(jobs)
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	return results, partialErr
}
