//go:build unix

package sessionfiles

import (
	"os"
	"syscall"
)

func openFile(root *os.Root, path string) (*os.File, error) {
	// A replacement FIFO must not block before ReadLines can reject its type.
	return root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
