package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Link is a display label and its unopened Markdown destination.
type Link struct{ Label, Target string }

type linkSpan struct {
	start, end int
	target     string
}

const oscLink = "\x1b]8;"

// LinkAt returns the link at zero-based viewport cell coordinates, if any.
func (p Preview) LinkAt(x, y int) string {
	if !p.visible || x < 0 || y < 0 || x >= p.viewport.Width() || y >= p.viewport.Height() {
		return ""
	}
	for _, link := range p.linkSpans[y+p.viewport.YOffset()] {
		if link.start <= x && x < link.end {
			return link.target
		}
	}
	return ""
}

// Index the renderer's markers after wrapping, then remove them so mouse routing stays with the app.
func indexRenderedLinks(rendered string) (string, map[int][]linkSpan) {
	if !strings.Contains(rendered, oscLink) {
		return rendered, nil
	}
	spans := make(map[int][]linkSpan)
	var output strings.Builder
	var target string
	row := 0
	for line := range strings.SplitSeq(rendered, "\n") {
		if row > 0 {
			output.WriteByte('\n')
		}
		column := 0
		for {
			prefix, _, found := strings.Cut(line, oscLink)
			output.WriteString(prefix)
			if target != "" {
				plain := ansi.Strip(prefix)
				if label := strings.TrimSpace(plain); label != "" {
					start := column + ansi.StringWidth(plain[:strings.Index(plain, label)])
					spans[row] = append(spans[row], linkSpan{start, start + ansi.StringWidth(label), target})
				}
			}
			if !found {
				break
			}
			column += ansi.StringWidth(prefix)
			sequence, _, length, _ := ansi.DecodeSequence(line[len(prefix):], 0, nil)
			if length == 0 {
				break
			}
			payload, _ := strings.CutPrefix(sequence, oscLink)
			payload, complete := strings.CutSuffix(payload, "\x07")
			if !complete {
				payload, complete = strings.CutSuffix(payload, "\x1b\\")
			}
			target = ""
			if complete {
				_, href, _ := strings.Cut(payload, ";")
				target = markdownDestination([]byte(href))
			}
			line = line[len(prefix)+length:]
		}
		row++
	}
	return output.String(), spans
}

func markdownDestination(raw []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(raw))))
}

// Links lists distinct Markdown links and web autolinks in transcript order.
func (p Preview) Links() []Link {
	markdown := goldmark.New(goldmark.WithExtensions(extension.Linkify))
	var links []Link
	seen := make(map[string]bool)
	for _, block := range p.blocks {
		if block.Kind != BlockAgent {
			continue
		}
		source := []byte(terminalText(block.Body))
		root := markdown.Parser().Parse(text.NewReader(source))
		_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			var label, target string
			switch n := node.(type) {
			case *ast.Link:
				label = string(n.Text(source))
				target = markdownDestination(n.Destination)
			case *ast.AutoLink:
				if n.AutoLinkType != ast.AutoLinkURL {
					return ast.WalkContinue, nil
				}
				label, target = string(n.Label(source)), string(n.URL(source))
				lower := strings.ToLower(target)
				if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
					return ast.WalkContinue, nil
				}
			}
			if target != "" && !seen[target] {
				seen[target] = true
				links = append(links, Link{Label: singleLine(label), Target: target})
			}
			return ast.WalkContinue, nil
		})
	}
	return links
}
