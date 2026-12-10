package tui

import (
	"bytes"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	glamour "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var numericMarkdownEntity = regexp.MustCompile(`&#(?:[xX][0-9a-fA-F]+|[0-9]+);?`)
var localLineReference = regexp.MustCompile(`:[0-9]+(:[0-9]+)?(#L[0-9]+(-L[0-9]+)?)?$`)

func previewMarkdown(width int) goldmark.Markdown {
	theme := styles.DarkStyleConfig
	var margin uint
	theme.Document.Margin = &margin
	markdown := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
	// Keep the extension parsers, but replace their HTML renderers with Glamour.
	markdown.SetRenderer(renderer.NewRenderer(renderer.WithNodeRenderers(
		util.Prioritized(glamour.NewRenderer(glamour.Options{Styles: theme, WordWrap: width}), 1000),
	)))
	return markdown
}

func renderPreviewMarkdown(markdown goldmark.Markdown, body string) (string, error) {
	// Glamour decodes numeric HTML entities from text nodes after raw controls have been stripped.
	if strings.Contains(body, "&#") {
		body = numericMarkdownEntity.ReplaceAllStringFunc(body, func(ref string) string {
			if strings.ContainsFunc(html.UnescapeString(ref), unicode.IsControl) {
				return "�"
			}
			return ref
		})
	}
	source := []byte(body)
	doc := markdown.Parser().Parse(text.NewReader(source))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if link, ok := node.(*ast.Link); ok && entering && localLineReference.Match(link.Destination) {
			href := string(link.Destination)
			if _, err := url.Parse(href); err != nil && !strings.Contains(href, "://") {
				// Prefix a relative filename-then-line reference so it isn't mistaken for a URI scheme.
				if _, err := url.Parse("./" + href); err == nil {
					link.Destination = []byte("./" + href)
				}
			}
		}
		return ast.WalkContinue, nil
	})
	var buf bytes.Buffer
	err := markdown.Renderer().Render(&buf, source, doc)
	return buf.String(), err
}
