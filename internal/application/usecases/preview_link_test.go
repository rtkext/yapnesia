package usecases_test

import (
	"context"
	"path/filepath"
	"testing"

	"yapnesia/internal/application/usecases"
)

type previewHost struct{ file, web string }

func (h *previewHost) ReadText(_ context.Context, path string) (string, bool, error) {
	h.file = path
	return "file text", true, nil
}

func (h *previewHost) OpenWeb(_ context.Context, url string) error {
	h.web = url
	return nil
}

func TestPreviewLinkOpensFilePathsAndLineAnchors(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "workspace")
	for _, tc := range []struct {
		href, want string
		line       int
	}{
		{"./dir/a%20b.go#L8-L10", filepath.Join(cwd, "dir", "a b.go"), 8},
		{"main.go:42", filepath.Join(cwd, "main.go"), 42},
		{"main.go:42:2", filepath.Join(cwd, "main.go"), 42},
		{"Makefile:42", filepath.Join(cwd, "Makefile"), 42},
		{".env:2", filepath.Join(cwd, ".env"), 2},
		{"./main.go%3A42", filepath.Join(cwd, "main.go:42"), 0},
		{"file://localhost/tmp/tests.go#L12", "/tmp/tests.go", 12},
		{"/tmp/tests.go:6", "/tmp/tests.go", 6},
	} {
		host := &previewHost{}
		got, err := usecases.NewPreviewLinkUseCase(host).Execute(t.Context(), cwd, tc.href)
		if err != nil || got.Path != tc.want || host.file != tc.want || got.Line != tc.line || got.Text != "file text" || !got.Truncated || host.web != "" {
			t.Errorf("Execute(%q) = %+v, %v; host=%+v", tc.href, got, err, host)
		}
	}
}

func TestPreviewLinkOnlyLaunchesWebURLs(t *testing.T) {
	host := &previewHost{}
	usecase := usecases.NewPreviewLinkUseCase(host)
	const web = "https://example.test/a?x=1&y=two#section"
	got, err := usecase.Execute(t.Context(), "", web)
	if err != nil || host.web != web || host.file != "" || got.Path != "" {
		t.Fatalf("expected web launcher only; got %+v, %v, host=%+v", got, err, host)
	}
	for _, href := range []string{"javascript:alert(1)", "data:text/plain,x", "mailto:a@example.test", "https:example.test", "https:///path",
		"https://example.test:99999/", "https://example.test/?x=%zz", "ftp://example.test/file:42",
		"file://remote/tmp/file", "//remote/tmp/file", "file:relative.txt", "#section", "missing-cwd.txt", "/tmp/bad%00path"} {
		*host = previewHost{}
		if _, err := usecase.Execute(t.Context(), "", href); err == nil || host.file != "" || host.web != "" {
			t.Errorf("unsafe or unresolved link %q reached a host operation: %v, %+v", href, err, host)
		}
	}
}
