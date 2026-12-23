// Package richtext converts legacy plain text and sanitizes article HTML.
package richtext

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/maxaixs/mandat/backend/internal/models"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// paragraphTag is the block of text without a heading.
const paragraphTag = "p"

// PlainToHTML converts legacy plain text into escaped paragraphs and line breaks.
func PlainToHTML(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	var out strings.Builder
	var paragraph []string
	flush := func() {
		if len(paragraph) == 0 {
			return
		}
		out.WriteString("<p>")
		for i, line := range paragraph {
			if i > 0 {
				out.WriteString("<br>")
			}
			out.WriteString(html.EscapeString(line))
		}
		out.WriteString("</p>")
		paragraph = paragraph[:0]
	}

	for _, line := range strings.Split(trimmed, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		paragraph = append(paragraph, line)
	}
	flush()
	return out.String()
}

// SanitizeHTML keeps the rich-text allowlist and normalizes the markup.
func SanitizeHTML(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	if !looksLikeHTML(raw) {
		// Tagless HTML: its entities are decoded so they are not escaped twice.
		return PlainToHTML(html.UnescapeString(raw))
	}

	nodes, err := parseFragment(raw)
	if err != nil {
		return PlainToHTML(raw)
	}

	var writer blockWriter
	writer.visit(nodes, paragraphTag)
	writer.flush(paragraphTag)

	return writer.out.String()
}

// Normalize converts a stored text according to its format.
func Normalize(raw string, format models.TextFormat) string {
	if format == models.TextFormatHTML {
		return SanitizeHTML(raw)
	}
	return PlainToHTML(raw)
}

// VisibleText returns the collapsed visible text of an HTML fragment.
func VisibleText(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	nodes, err := parseFragment(rawHTML)
	if err != nil {
		return ""
	}

	var text strings.Builder
	for _, node := range nodes {
		collectVisibleText(&text, node)
	}
	textValue := strings.ReplaceAll(text.String(), "\u00a0", " ")
	return strings.Join(strings.Fields(textValue), " ")
}

func parseFragment(raw string) ([]*html.Node, error) {
	context := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	return html.ParseFragment(strings.NewReader(raw), context)
}

func looksLikeHTML(raw string) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '<' || i+1 >= len(raw) {
			continue
		}
		c := raw[i+1]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '/' || c == '!' || c == '?' {
			return true
		}
	}
	return false
}

// blockWriter collects inline markup and writes it out block by block.
type blockWriter struct {
	out    strings.Builder
	inline strings.Builder
}

// visit renders nodes as content of a tag block; a nested block element ends the current
// block and starts its own, so no two paragraphs run together.
func (w *blockWriter) visit(nodes []*html.Node, tag string) {
	for _, node := range nodes {
		switch {
		case node.Type == html.ElementNode && droppedElement(node.Data):
		case node.Type == html.ElementNode && blockTag(node.Data) != "":
			nested := blockTag(node.Data)
			w.flush(tag)
			w.visit(childNodes(node), nested)
			w.flush(nested)
		case node.Type == html.ElementNode && containsBlock(node):
			w.visit(childNodes(node), tag)
		default:
			renderInlineNode(&w.inline, node)
		}
	}
}

// flush writes the collected inline markup as a tag block unless it shows no text; line breaks
// at its end are dropped, as in the editor.
func (w *blockWriter) flush(tag string) {
	content := strings.TrimSpace(w.inline.String())
	for strings.HasSuffix(content, "<br>") {
		content = strings.TrimSpace(strings.TrimSuffix(content, "<br>"))
	}
	w.inline.Reset()
	if VisibleText(content) != "" {
		w.out.WriteString("<" + tag + ">" + content + "</" + tag + ">")
	}
}

func childNodes(parent *html.Node) []*html.Node {
	var nodes []*html.Node
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		nodes = append(nodes, child)
	}

	return nodes
}

func containsBlock(parent *html.Node) bool {
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && (blockTag(child.Data) != "" || containsBlock(child)) {
			return true
		}
	}

	return false
}

func renderInlineChildren(out *strings.Builder, parent *html.Node) {
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		renderInlineNode(out, child)
	}
}

func renderInlineNode(out *strings.Builder, node *html.Node) {
	switch node.Type {
	case html.TextNode:
		out.WriteString(html.EscapeString(node.Data))
	case html.ElementNode:
		if droppedElement(node.Data) {
			return
		}
		switch node.Data {
		case "br":
			out.WriteString("<br>")
		case "strong", "em", "q":
			out.WriteString("<" + node.Data + ">")
			renderInlineChildren(out, node)
			out.WriteString("</" + node.Data + ">")
		case "a":
			renderAnchor(out, node)
		default:
			renderInlineChildren(out, node)
		}
	}
}

func renderAnchor(out *strings.Builder, node *html.Node) {
	var text strings.Builder
	renderInlineChildren(&text, node)

	href, ok := attributeValue(node, "href")
	if !ok {
		out.WriteString(text.String())
		return
	}
	normalized, _, external := normalizeLinkURL(href)
	if normalized == "" {
		out.WriteString(text.String())
		return
	}

	out.WriteString(`<a href="`)
	out.WriteString(html.EscapeString(normalized))
	out.WriteString(`"`)
	if external {
		out.WriteString(` target="_blank" rel="noopener noreferrer"`)
	}
	out.WriteString(">")
	out.WriteString(text.String())
	out.WriteString("</a>")
}

func attributeValue(node *html.Node, key string) (string, bool) {
	for _, attr := range node.Attr {
		if attr.Key == key {
			return attr.Val, true
		}
	}
	return "", false
}

// blockTag returns the allowed tag a block element is stored as, or "" for an inline one;
// the list mirrors the editor's (frontend lib/rich-text).
func blockTag(name string) string {
	switch name {
	case "h1", "h2":
		return "h2"
	case "h3", "h4", "h5", "h6":
		return "h3"
	case "p", "div", "ul", "ol", "li", "blockquote", "pre", "section", "article", "header", "footer",
		"table", "tbody", "thead", "tr", "td", "th", "figure":
		return paragraphTag
	}

	return ""
}

func droppedElement(name string) bool {
	switch name {
	case "script", "style", "iframe", "object", "embed", "svg", "math", "noscript", "template":
		return true
	}
	return false
}

func collectVisibleText(out *strings.Builder, node *html.Node) {
	switch node.Type {
	case html.TextNode:
		out.WriteString(node.Data)
	case html.ElementNode:
		if droppedElement(node.Data) {
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			collectVisibleText(out, child)
		}
	}
}

func normalizeLinkURL(raw string) (string, bool, bool) {
	link := strings.TrimSpace(raw)
	if link == "" {
		return "", false, false
	}
	for _, r := range link {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '\\' {
			return "", false, false
		}
	}
	if strings.HasPrefix(link, "//") {
		return "", false, false
	}
	if strings.HasPrefix(link, "/") {
		return link, true, false
	}

	lower := strings.ToLower(link)
	if strings.HasPrefix(lower, "mailto:") {
		if len(link) == len("mailto:") {
			return "", false, false
		}
		return link, true, false
	}
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if !hasHost(link) {
			return "", false, false
		}
		return link, true, true
	}
	if hasOtherScheme(link) {
		return "", false, false
	}

	candidate := "https://" + link
	if !hasHost(candidate) {
		return "", false, false
	}
	return candidate, true, true
}

// hasHost reports whether an http(s) link names a valid host. The rest is not parsed: browsers
// open a path with a stray "%", which url.Parse rejects.
func hasHost(link string) bool {
	start := strings.Index(link, "://") + len("://")
	if end := strings.IndexAny(link[start:], "/?#"); end >= 0 {
		link = link[:start+end]
	}
	parsed, err := url.Parse(link)

	return err == nil && parsed.Hostname() != ""
}

func hasOtherScheme(link string) bool {
	colon := strings.IndexByte(link, ':')
	if colon <= 0 {
		return false
	}
	if slash := strings.IndexAny(link, "/?#"); slash >= 0 && slash < colon {
		return false
	}
	prefix := link[:colon]
	if strings.ContainsRune(prefix, '.') {
		return false
	}
	for i, r := range prefix {
		if i == 0 {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
				return false
			}
			continue
		}
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '+' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
