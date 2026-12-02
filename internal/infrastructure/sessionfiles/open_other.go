//go:build !unix

package sessionfiles

import (
	"fmt"
	"os"
)

func openFile(root *os.Root, path string) (*os.File, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	return root.Open(path)
}
