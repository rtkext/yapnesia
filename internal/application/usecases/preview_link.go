package usecases

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"yapnesia/internal/application/ports"
)

// LinkedFile is empty when a web link was opened instead of a file.
type LinkedFile struct {
	Path, Text string
	Line       int
	Truncated  bool
}

type PreviewLinkUseCase struct{ host ports.PreviewLinkHost }

func NewPreviewLinkUseCase(host ports.PreviewLinkHost) PreviewLinkUseCase {
	return PreviewLinkUseCase{host: host}
}

func (u PreviewLinkUseCase) Execute(ctx context.Context, cwd, href string) (LinkedFile, error) {
	if err := ctx.Err(); err != nil {
		return LinkedFile{}, err
	}
	href = strings.TrimSpace(href)
	if href == "" || strings.ContainsFunc(href, unicode.IsControl) {
		return LinkedFile{}, errors.New("invalid link")
	}
	target, line, err := parsePreviewLink(href)
	if err != nil {
		return LinkedFile{}, err
	}
	if target.Scheme == "http" || target.Scheme == "https" {
		if err := validateWebLink(target); err != nil {
			return LinkedFile{}, err
		}
		return LinkedFile{}, u.host.OpenWeb(ctx, target.String())
	}
	path, line, err := resolveFileLink(cwd, target, line)
	if err != nil {
		return LinkedFile{}, err
	}
	text, truncated, err := u.host.ReadText(ctx, path)
	if err != nil {
		return LinkedFile{}, err
	}
	return LinkedFile{Path: path, Text: text, Line: line, Truncated: truncated}, nil
}

func validateWebLink(target *url.URL) error {
	if target.Hostname() == "" || target.Opaque != "" || target.User != nil || strings.HasSuffix(target.Host, ":") {
		return errors.New("invalid web URL")
	}
	if port := target.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errors.New("invalid web URL port")
		}
	}
	if _, err := url.QueryUnescape(target.RawQuery); err != nil {
		return errors.New("invalid web URL query")
	}
	return nil
}

func parsePreviewLink(href string) (*url.URL, int, error) {
	path, fragment, hasFragment := strings.Cut(href, "#")
	scheme, _, _ := strings.Cut(path, ":")
	line := 0
	switch strings.ToLower(scheme) {
	case "http", "https", "file":
	default:
		if !strings.Contains(path, "://") {
			// Parse local line references before url.Parse can take Makefile:42 for an opaque URI.
			path, line = splitLineSuffix(path)
			if line != 0 {
				href = path
				if hasFragment {
					href += "#" + fragment
				}
			}
		}
	}
	target, err := url.Parse(href)
	return target, line, err
}

func resolveFileLink(cwd string, target *url.URL, line int) (string, int, error) {
	fragment, _, _ := strings.Cut(target.Fragment, "-")
	if digits, ok := strings.CutPrefix(fragment, "L"); ok {
		if n := linkLine(digits); n != 0 {
			line = n
		}
	}
	path, suffix := splitLineSuffix(target.EscapedPath())
	switch target.Scheme {
	case "file":
		if target.Opaque != "" || !strings.HasPrefix(path, "/") || (target.Host != "" && !strings.EqualFold(target.Host, "localhost")) {
			return "", 0, errors.New("file URI must refer to an absolute local path")
		}
	case "":
		if target.Host != "" {
			return "", 0, errors.New("remote link requires an http or https scheme")
		}
	default:
		return "", 0, fmt.Errorf("unsupported link scheme %q", target.Scheme)
	}
	if path == "" || target.User != nil || target.RawQuery != "" || target.ForceQuery {
		return "", 0, errors.New("invalid file link")
	}
	decoded, err := url.PathUnescape(path)
	if err != nil || strings.ContainsFunc(decoded, unicode.IsControl) {
		return "", 0, errors.New("invalid file path")
	}
	if !filepath.IsAbs(decoded) {
		if !filepath.IsAbs(cwd) {
			return "", 0, errors.New("relative file link has no session working directory")
		}
		decoded = filepath.Join(cwd, decoded)
	}
	if line == 0 {
		line = suffix
	}
	return filepath.Clean(decoded), line, nil
}

func splitLineSuffix(path string) (string, int) {
	i := strings.LastIndexByte(path, ':')
	if i < 1 {
		return path, 0
	}
	line := linkLine(path[i+1:])
	if line == 0 {
		return path, 0
	}
	base := path[:i]
	if j := strings.LastIndexByte(base, ':'); j > 0 {
		if n := linkLine(base[j+1:]); n > 0 {
			return base[:j], n
		}
	}
	return base, line
}

func linkLine(value string) int {
	n, err := strconv.ParseUint(value, 10, strconv.IntSize-1)
	if err != nil {
		return 0
	}
	return int(n)
}
