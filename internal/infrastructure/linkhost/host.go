package linkhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"yapnesia/internal/infrastructure/sessionfiles"

	"github.com/charmbracelet/x/ansi"
)

const previewBytes = 256 << 10

type Host struct{}

func (Host) ReadText(ctx context.Context, path string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false, err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	base := filepath.Base(path)
	entry, err := root.Lstat(base)
	if err != nil {
		return "", false, err
	}
	if !entry.Mode().IsRegular() {
		return "", false, errors.New("not a regular file")
	}
	var content strings.Builder
	info, err := sessionfiles.ReadPrefixLines(ctx, root, base, previewBytes, func(line []byte, terminated bool) (bool, error) {
		content.Write(line)
		if terminated {
			content.WriteByte('\n')
		}
		return true, nil
	})
	if err != nil {
		return "", false, err
	}
	truncated := info.Size() > previewBytes
	text := content.String()
	if truncated {
		// The byte budget may end in the middle of a UTF-8 rune.
		for i := len(text) - 1; i >= max(0, len(text)-utf8.UTFMax); i-- {
			if utf8.RuneStart(text[i]) {
				if !utf8.FullRuneInString(text[i:]) {
					text = text[:i]
				}
				break
			}
		}
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') || strings.ContainsFunc(ansi.Strip(text), func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) {
		return "", false, errors.New("file is not UTF-8 text")
	}
	return text, truncated, nil
}

func (Host) OpenWeb(ctx context.Context, url string) error {
	var opener string
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "linux":
		opener = "xdg-open"
	default:
		return errors.New("opening the default browser is unsupported on this platform")
	}
	if err := exec.CommandContext(ctx, opener, url).Run(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	return nil
}
