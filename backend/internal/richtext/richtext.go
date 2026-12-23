// Package richtext converts legacy plain text and sanitizes article HTML.
package richtext

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/maxaixs/mandat/backend/internal/models"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// paragraphTag is the block of text without a heading.
const paragraphTag = "p"

// mediaMarkerPattern matches the markers SanitizeHTML writes; the SQL source hash repeats it.
const mediaMarkerPattern = `<figure data-(?:photo="\d+"|telegram="[A-Za-z0-9_]+/\d+")></figure>`

var (
	// mediaMarker is the place of an article photo or a Telegram post in a sanitized text: the
	// photo's 1-based position in the article's list, or the post as channel/id.
	mediaMarker  = regexp.MustCompile(mediaMarkerPattern)
	photoNumber  = regexp.MustCompile(`^[1-9]\d?$`)
	telegramPost = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}/[1-9][0-9]{0,9}$`)
	textBlock    = regexp.MustCompile(`(?s)<p>.*?</p>|<h2>.*?</h2>|<h3>.*?</h3>`)
	lineBreak    = regexp.MustCompile(`(?:\s*<br>)+\s*`)
	anyBreak     = regexp.MustCompile(`\s*</p>(?:` + mediaMarkerPattern + `)*<p>\s*|(?:\s*<br>)+\s*`)
)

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

// StripMarkers removes the photo and Telegram markers of a sanitized text.
func StripMarkers(sanitized string) string {
	return mediaMarker.ReplaceAllString(sanitized, "")
}

// PlaceMarkers gives a sanitized text the media markers of another one, the original it was
// translated from: each after the same line, or at the same share of the lines, but not between
// a heading and its text, when the numbers of lines differ. A <p> is split to let a marker in.
func PlaceMarkers(text, original string) string {
	text = StripMarkers(text)
	from, to := linePlaces(original), linePlaces(text)
	last, lastTo := len(from)-1, len(to)-1

	var out strings.Builder
	written, current := 0, -1
	for _, marker := range mediaMarker.FindAllStringIndex(original, -1) {
		place := 0
		for place < last && from[place+1].end <= marker[0] {
			place++
		}
		if last != lastTo && last > 0 {
			atEnd := place == last
			place = (2*place*lastTo + last) / (2 * last)
			for !atEnd && to[place].afterHeading {
				place--
			}
		}
		if place != current {
			if current >= 0 && to[current].splits {
				out.WriteString("<p>")
			}
			out.WriteString(text[written:to[place].start])
			if to[place].splits {
				out.WriteString("</p>")
			}
			written, current = to[place].end, place
		}
		out.WriteString(original[marker[0]:marker[1]])
	}
	if current >= 0 && to[current].splits {
		out.WriteString("<p>")
	}
	out.WriteString(text[written:])

	return out.String()
}

// SameWithoutMarkers reports whether two sanitized texts differ only by media markers, or by a
// line break that is a paragraph break in the other text at a marker: media between two lines
// splits their paragraph.
func SameWithoutMarkers(a, b string) bool {
	linesA, breaksA := splitLines(a)
	linesB, breaksB := splitLines(b)

	return slices.Equal(linesA, linesB) && slices.EqualFunc(breaksA, breaksB, func(x, y string) bool {
		return x == y || mediaMarker.MatchString(x) || mediaMarker.MatchString(y)
	})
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

// linePlace is a place between two lines of a sanitized text: a block boundary, or the line
// break text[start:end] where a <p> has to be split.
type linePlace struct {
	start, end   int
	splits       bool
	afterHeading bool
}

// linePlaces returns the places for media: the start of the text and the end of every line. A
// <br> inside an inline tag, before any text of its line or after the last one ends no line.
func linePlaces(text string) []linePlace {
	places := []linePlace{{}}
	for _, block := range textBlock.FindAllStringIndex(text, -1) {
		if strings.HasPrefix(text[block[0]:], "<p>") {
			content := block[0] + len("<p>")
			line := content
			for _, br := range lineBreak.FindAllStringIndex(text[content:block[1]], -1) {
				start, end := content+br[0], content+br[1]
				before := text[content:start]
				open := strings.Count(before, "<") - strings.Count(before, "<br>") - 2*strings.Count(before, "</")
				if open != 0 || VisibleText(text[line:start]) == "" || VisibleText(text[end:block[1]]) == "" {
					continue
				}
				places = append(places, linePlace{start: start, end: end, splits: true})
				line = end
			}
		}
		heading := !strings.HasPrefix(text[block[0]:], "<p>")
		places = append(places, linePlace{start: block[1], end: block[1], afterHeading: heading})
	}

	return places
}

// splitLines cuts a sanitized text at its line and paragraph breaks and returns the lines
// without media markers and the breaks between them.
func splitLines(text string) ([]string, []string) {
	var lines, breaks []string
	start := 0
	for _, found := range anyBreak.FindAllStringIndex(text, -1) {
		lines = append(lines, StripMarkers(text[start:found[0]]))
		breaks = append(breaks, strings.Join(strings.Fields(text[found[0]:found[1]]), " "))
		start = found[1]
	}

	return append(lines, StripMarkers(text[start:])), breaks
}

// blockWriter collects inline markup and writes it out block by block.
type blockWriter struct {
	out     strings.Builder
	inline  strings.Builder
	markers []string
}

// visit renders nodes as content of a tag block; a nested block element ends the current
// block and starts its own, so no two paragraphs run together.
func (w *blockWriter) visit(nodes []*html.Node, tag string) {
	for _, node := range nodes {
		switch {
		case node.Type == html.ElementNode && droppedElement(node.Data):
		case markerOf(node) != "":
			w.flush(tag)
			w.writeMarker(markerOf(node))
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

// writeMarker writes a media marker; a photo or a post has one place, the first.
func (w *blockWriter) writeMarker(marker string) {
	if slices.Contains(w.markers, marker) {
		return
	}
	w.markers = append(w.markers, marker)
	w.out.WriteString(marker)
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

// markerOf returns the clean marker of a photo or Telegram element, or "" for any other node.
func markerOf(node *html.Node) string {
	if node.Type != html.ElementNode || node.Data != "figure" {
		return ""
	}
	if number, _ := attributeValue(node, "data-photo"); photoNumber.MatchString(number) {
		return `<figure data-photo="` + number + `"></figure>`
	}
	if post, _ := attributeValue(node, "data-telegram"); telegramPost.MatchString(post) {
		// Telegram ignores the case of channel names.
		return `<figure data-telegram="` + strings.ToLower(post) + `"></figure>`
	}

	return ""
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
