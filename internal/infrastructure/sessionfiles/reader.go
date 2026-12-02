package sessionfiles

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
)

const maxLineBytes = 16 << 20

var ErrLineTooLong = errors.New("record exceeds the 16 MiB line limit")

type lineVisitor = func(line []byte, terminated bool) (bool, error)

// ReadLines reads only the prefix present when the file is opened. The visitor
// can stop early; the line it receives is valid until it returns.
func ReadLines(ctx context.Context, root *os.Root, path string, visit lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, math.MaxInt64, 0, visit, nil)
}

// ReadPrefixLines stops at the byte budget as well as the opening file size.
// A line cut by the budget is delivered without a terminator.
func ReadPrefixLines(ctx context.Context, root *os.Root, path string, maxBytes int64, visit lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, maxBytes, 0, visit, nil)
}

// ReadEdgeLines samples the prefix and suffix of the same snapshot. Stopping
// the prefix visitor does not skip the suffix, whose partial first line is ignored.
func ReadEdgeLines(ctx context.Context, root *os.Root, path string, headBytes, tailBytes int64, head, tail lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, headBytes, tailBytes, head, tail)
}

func readLines(ctx context.Context, root *os.Root, path string, headBytes, tailBytes int64, head, tail lineVisitor) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := openFile(root, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	// os.Root confines symlinks to the root, but still follows them.
	entry, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !entry.Mode().IsRegular() || !os.SameFile(info, entry) {
		return nil, fmt.Errorf("%s: file changed or is a symlink", path)
	}
	size := min(info.Size(), max(0, headBytes))
	reader := bufio.NewReader(io.LimitReader(file, size))
	if err := walkLines(ctx, path, reader, head); err != nil {
		return nil, err
	}
	if tailBytes > 0 {
		start := max(0, info.Size()-tailBytes)
		skipFirst := start > 0
		if skipFirst {
			// Include the preceding byte so skipping the first line works
			// even when the budget starts exactly on a record boundary.
			start--
		}
		reader.Reset(io.NewSectionReader(file, start, info.Size()-start))
		if err := walkLines(ctx, path, reader, func(line []byte, terminated bool) (bool, error) {
			if skipFirst {
				skipFirst = false
				return true, nil
			}
			return tail(line, terminated)
		}); err != nil {
			return nil, err
		}
	}
	return info, nil
}

func walkLines(ctx context.Context, path string, reader *bufio.Reader, visit lineVisitor) error {
	var partial []byte
	lineNumber := 1
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := reader.ReadSlice('\n')
		terminated := readErr == nil
		if terminated {
			line = line[:len(line)-1]
		}
		if len(line)+len(partial) > maxLineBytes {
			return fmt.Errorf("%s:%d: %w", path, lineNumber, ErrLineTooLong)
		}
		switch readErr {
		case bufio.ErrBufferFull:
			partial = append(partial, line...)
			continue
		case io.EOF, nil:
		default:
			return fmt.Errorf("%s:%d: %w", path, lineNumber, readErr)
		}
		if len(partial) > 0 {
			partial = append(partial, line...)
			line = partial
		}
		if len(line) > 0 || terminated {
			more, err := visit(line, terminated)
			if err != nil {
				return fmt.Errorf("%s:%d: %w", path, lineNumber, err)
			}
			if !more {
				return nil
			}
		}
		if !terminated {
			return nil
		}
		partial = partial[:0]
		lineNumber++
	}
}
