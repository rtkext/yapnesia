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
	"strings"

	"github.com/klauspost/compress/zstd"
)

const maxLineBytes = 16 << 20

var ErrLineTooLong = errors.New("record exceeds the 16 MiB line limit")

type lineVisitor = func(line []byte, terminated bool) (bool, error)

// ReadLines reads only the prefix present when the file is opened. The visitor
// can stop early; the line it receives is valid until it returns.
func ReadLines(ctx context.Context, root *os.Root, path string, visit lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, math.MaxInt64, 0, visit, nil, nil)
}

// ReadAvailableLines streams plain or .zst files. It skips oversized records
// and reports the first omission.
// A read or visitor error stops the scan but keeps the opened file's info.
func ReadAvailableLines(ctx context.Context, root *os.Root, path string, visit lineVisitor) (fs.FileInfo, error) {
	var skipped error
	info, err := readLines(ctx, root, path, math.MaxInt64, 0, visit, nil, &skipped)
	return info, errors.Join(err, skipped)
}

// ReadPrefixLines stops at the byte budget as well as the opening file size.
// A line cut by the budget is delivered without a terminator.
func ReadPrefixLines(ctx context.Context, root *os.Root, path string, maxBytes int64, visit lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, maxBytes, 0, visit, nil, nil)
}

// ReadEdgeLines samples the prefix and suffix of the same snapshot. Stopping
// the prefix visitor does not skip the suffix, whose partial first line is ignored.
func ReadEdgeLines(ctx context.Context, root *os.Root, path string, headBytes, tailBytes int64, head, tail lineVisitor) (fs.FileInfo, error) {
	return readLines(ctx, root, path, headBytes, tailBytes, head, tail, nil)
}

func readLines(ctx context.Context, root *os.Root, path string, headBytes, tailBytes int64, head, tail lineVisitor, skipped *error) (fs.FileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, info, err := OpenRegular(root, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	size := min(info.Size(), max(0, headBytes))
	input := io.LimitReader(file, size)
	if skipped != nil && strings.HasSuffix(path, ".zst") {
		decoder, err := zstd.NewReader(input, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(64<<20))
		if err != nil {
			return info, fmt.Errorf("%s: %w", path, err)
		}
		defer decoder.Close()
		input = decoder
	}
	reader := bufio.NewReader(input)
	if err := walkLines(ctx, path, reader, head, skipped); err != nil {
		if skipped != nil {
			return info, err
		}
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
		}, nil); err != nil {
			return nil, err
		}
	}
	return info, nil
}

// OpenRegular opens a seekable read-only file under root. The caller closes it.
func OpenRegular(root *os.Root, path string) (*os.File, fs.FileInfo, error) {
	file, err := openFile(root, path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s: not a regular file", path)
	}
	if err == nil {
		// os.Root confines symlinks to the root, but still follows them.
		var entry fs.FileInfo
		entry, err = root.Lstat(path)
		if err == nil && (!entry.Mode().IsRegular() || !os.SameFile(info, entry)) {
			err = fmt.Errorf("%s: file changed or is a symlink", path)
		}
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

func walkLines(ctx context.Context, path string, reader *bufio.Reader, visit lineVisitor, skipped *error) error {
	var partial []byte
	var discarding bool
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
		if readErr != nil && readErr != io.EOF && readErr != bufio.ErrBufferFull {
			return fmt.Errorf("%s:%d: %w", path, lineNumber, readErr)
		}
		if discarding || len(line)+len(partial) > maxLineBytes {
			if skipped == nil {
				return fmt.Errorf("%s:%d: %w", path, lineNumber, ErrLineTooLong)
			}
			if *skipped == nil {
				*skipped = fmt.Errorf("%s:%d: %w", path, lineNumber, ErrLineTooLong)
			}
			if readErr == io.EOF {
				return nil
			}
			discarding = !terminated
			if terminated {
				partial = partial[:0]
				lineNumber++
			}
			continue
		}
		if readErr == bufio.ErrBufferFull {
			partial = append(partial, line...)
			continue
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
