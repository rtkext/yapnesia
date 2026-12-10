package ports

import "context"

// PreviewLinkHost reads local text or opens a validated web URL after selection.
type PreviewLinkHost interface {
	ReadText(ctx context.Context, path string) (text string, truncated bool, err error)
	OpenWeb(ctx context.Context, url string) error
}
