//go:build darwin || linux

package sessionfiles_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"yapnesia/internal/infrastructure/sessionfiles"
)

func TestReadLinesRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := sessionfiles.ReadLines(ctx, root, "fifo", func([]byte, bool) (bool, error) { return false, nil })
		finished <- err
	}()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("read accepted a FIFO")
		}
	case <-time.After(time.Second):
		cancel()
		if writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			writer.Close()
		}
		t.Fatal("opening a FIFO blocked")
	}
}
