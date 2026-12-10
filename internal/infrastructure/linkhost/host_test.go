package linkhost_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"yapnesia/internal/infrastructure/linkhost"
)

func TestReadTextBoundsPreviewAndRejectsBinaryAndNonregularTargets(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	host := linkhost.Host{}
	const small = "Первая строка\r\nLast line"
	path := write("text", small)
	if got, limited, err := host.ReadText(t.Context(), path); err != nil || limited || got != small {
		t.Fatalf("small file = %q, %v, %v", got, limited, err)
	}
	large := "x" + strings.Repeat("€", 100_000)
	if got, limited, err := host.ReadText(t.Context(), write("large", large)); err != nil || !limited || len(got) > 256<<10 || !utf8.ValidString(got) || !strings.HasPrefix(large, got) {
		t.Fatalf("expected a bounded UTF-8 prefix, got %d bytes, limited=%v, err=%v", len(got), limited, err)
	}
	for _, p := range []string{write("binary", "abc\x00def"), write("controls", "abc\x01\x02def"), write("bad-utf8", "bad\xff"), dir} {
		if _, _, err := host.ReadText(t.Context(), p); err == nil {
			t.Errorf("should reject %q", p)
		}
	}
}

func TestReadTextFollowsSymlinksOnlyToRegularTextFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "text"), []byte("text target\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "binary"), []byte{'x', 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"alias": "text", "chain": "alias", "dangling": "missing", "loop": "loop", "dir-alias": ".", "binary-alias": "binary"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	host := linkhost.Host{}
	if got, limited, err := host.ReadText(t.Context(), filepath.Join(dir, "chain")); err != nil || limited || got != "text target\n" {
		t.Errorf("expected symlink chain to resolve to text, got %q, %v, %v", got, limited, err)
	}
	for _, name := range []string{"dangling", "loop", "dir-alias", "binary-alias"} {
		if _, _, err := host.ReadText(t.Context(), filepath.Join(dir, name)); err == nil {
			t.Errorf("should reject symlink %q", name)
		}
	}
}

func TestOpenWebPassesSingleURLArgumentToDefaultBrowserLauncher(t *testing.T) {
	launcher := "open"
	if runtime.GOOS == "linux" {
		launcher = "xdg-open"
	} else if runtime.GOOS != "darwin" {
		t.Skip("no browser launcher for this platform")
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "arguments")
	t.Setenv("PATH", dir)
	t.Setenv("YAPNESIA_TEST_BROWSER_ARGS", dest)
	if err := os.WriteFile(filepath.Join(dir, launcher), []byte("#!/bin/sh\nprintf '%s\\n' \"$#\" \"$@\" > \"$YAPNESIA_TEST_BROWSER_ARGS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const url = "https://example.test/path?x=1&y=$HOME"
	if err := (linkhost.Host{}).OpenWeb(t.Context(), url); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(dest)
	if err != nil || string(args) != "1\n"+url+"\n" {
		t.Fatalf("browser args = %q, %v", args, err)
	}
}
