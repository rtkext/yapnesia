package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPreviewLinksUsesMarkdownAndOmitsCodeAndDuplicates(t *testing.T) {
	p := NewPreview()
	p.SetBlocks([]Block{
		{Kind: BlockUser, Body: "[not rendered as Markdown](https://user.example.test)"},
		{Kind: BlockAgent, Body: "[**Source**](<src/a b.go#L42>) and https://example.test/guide.\n\n" +
			"[again](<src/a b.go#L42>) and [reference][ref].\n\n[ref]: https://example.test/?x=1&amp;y=2\n\n" +
			"`[inline](https://inline.example.test)`\n\n```md\n[block](https://block.example.test)\n```\n"},
		{Kind: BlockTool, Body: "https://tool.example.test"},
	})
	want := []Link{
		{Label: "Source", Target: "src/a b.go#L42"},
		{Label: "https://example.test/guide", Target: "https://example.test/guide"},
		{Label: "reference", Target: "https://example.test/?x=1&y=2"},
	}
	if got := p.Links(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Links = %+v, want %+v", got, want)
	}
}

func TestPreviewLinkAtUsesRenderedCellsAndKeepsDuplicateLabelsDistinct(t *testing.T) {
	p := NewPreview()
	p.Resize(64, 10)
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "界 outside [same](./first.go) [same](https://example.test/second)"}})
	view := p.View()
	if strings.Contains(view, "\x1b]8;") {
		t.Fatal("terminal must not open app-owned hyperlinks itself")
	}
	var got []string
	for y, line := range strings.Split(ansi.Strip(view), "\n") {
		for i := 0; i < len(line); {
			prefix, _, found := strings.Cut(line[i:], "same")
			if !found {
				break
			}
			i += len(prefix)
			got = append(got, p.LinkAt(ansi.StringWidth(line[:i]), y))
			i += len("same")
		}
		if i := strings.Index(line, "outside"); i >= 0 && p.LinkAt(ansi.StringWidth(line[:i]), y) != "" {
			t.Fatal("ordinary text must not open a link")
		}
	}
	if want := []string{"./first.go", "https://example.test/second"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("clicked labels resolved to %v; want %v", got, want)
	}
}

func TestPreviewLinkAtFollowsWrappedTextAfterScrolling(t *testing.T) {
	p := NewPreview()
	p.Resize(20, 2)
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "[one two three four five six finalword](./one.go)"}})
	for range 10 {
		for y, line := range strings.Split(ansi.Strip(p.View()), "\n") {
			if i := strings.Index(line, "finalword"); i >= 0 {
				if got := p.LinkAt(ansi.StringWidth(line[:i]), y); got != "./one.go" {
					t.Fatalf("wrapped link after scrolling had target %q", got)
				}
				return
			}
		}
		p.ScrollLines(1)
	}
	t.Fatal("never found the wrapped portion of the link")
}

func TestPreviewRefreshMovesAndReplacesRenderedLinks(t *testing.T) {
	p := NewPreview()
	p.Resize(48, 16)
	blocks := []Block{
		{Kind: BlockUser, Body: "Original context"},
		{Kind: BlockAgent, Body: "[source](./first.go)"},
	}
	assertLink := func(want string) (int, int) {
		t.Helper()
		for y, line := range strings.Split(ansi.Strip(p.View()), "\n") {
			if i := strings.Index(line, "source"); i >= 0 {
				x := ansi.StringWidth(line[:i])
				if got := p.LinkAt(x, y); got != want {
					t.Fatalf("click on source resolved to %q; want %q", got, want)
				}
				return x, y
			}
		}
		t.Fatal("missing source link")
		return 0, 0
	}

	p.SetBlocks(blocks)
	x, y := assertLink("./first.go")
	blocks[0].Body = "Rewritten context\nwith an extra line"
	p.RefreshBlocks(blocks)
	assertLink("./first.go")
	if got := p.LinkAt(x, y); got != "" {
		t.Fatalf("original coordinates still resolve to %q", got)
	}

	blocks[1].Body = "[source](./second.go)"
	p.RefreshBlocks(blocks)
	assertLink("./second.go")
}

func TestPreviewLinksCannotBeForgedWithEncodedTerminalControls(t *testing.T) {
	p := NewPreview()
	p.Resize(90, 8)
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "Before &#x1b;]8;;https://example.test/forged&#7;forgedtext&#27;]8;;&#7; after"}})
	for y, line := range strings.Split(ansi.Strip(p.View()), "\n") {
		if i := strings.Index(line, "forgedtext"); i >= 0 {
			if got := p.LinkAt(ansi.StringWidth(line[:i]), y); got != "" {
				t.Fatalf("ordinary text forged a clickable destination: %q, view=%q", got, p.View())
			}
			return
		}
	}
	t.Fatalf("expected the plain text to remain visible: %q", p.View())
}

func TestPreviewLinkAtSupportsColonLineReferencesWithNonURIBasenames(t *testing.T) {
	p := NewPreview()
	p.Resize(90, 8)
	p.SetBlocks([]Block{{Kind: BlockAgent, Body: "[source](foo_test.go:12) and [dotenv](.env:2)"}})
	for _, tc := range []struct{ label, target string }{{"source", "./foo_test.go:12"}, {"dotenv", "./.env:2"}} {
		found := false
		for y, line := range strings.Split(ansi.Strip(p.View()), "\n") {
			if i := strings.Index(line, tc.label); i >= 0 {
				found = true
				if got := p.LinkAt(ansi.StringWidth(line[:i]), y); got != tc.target {
					t.Errorf("click on %s resolved to %q; want %q", tc.label, got, tc.target)
				}
			}
		}
		if !found {
			t.Errorf("missing link label %q", tc.label)
		}
	}
}
