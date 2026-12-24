package site

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// IndexFile is the SPA entry page inside the site directory.
const IndexFile = "index.html"

// Markers located in index.html at startup.
const (
	htmlLangMarker = `<html lang="`
	titleOpen      = "<title>"
	titleClose     = "</title>"
	scriptOpen     = "<script"
	scriptClose    = "</script>"
	rootOpen       = `<div id="root">`
)

// Fixed parts of the page CSP: the script hashes follow scriptSrc, the upload origins connectSrc.
// The Google hosts are the Analytics tag of index.html and what it sends.
const (
	scriptSrc  = "script-src 'self' https://*.googletagmanager.com"
	connectSrc = "connect-src 'self' https://*.googletagmanager.com https://*.google-analytics.com https://*.google.com"
	cspRest    = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; " +
		"media-src 'self' blob: https:; font-src 'self' data:; " +
		"frame-src https://www.youtube-nocookie.com https://player.vimeo.com https://t.me; " +
		"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
)

// Shell is index.html split around its <title> and <html lang>, so a page's tags can be
// written in without parsing the document on every request.
type Shell struct {
	raw          []byte
	beforeLang   string
	defaultLang  string
	beforeTitle  string
	afterTitle   string
	defaultTitle string
	csp          string
}

// LoadShell reads dir/index.html; a missing file or one without <title> is an error.
// connectURLs are the other endpoints the browser calls (the R2 direct uploads); their
// origins join connect-src, and empty or non-http values are skipped.
func LoadShell(dir string, connectURLs ...string) (*Shell, error) {
	raw, err := os.ReadFile(filepath.Join(dir, IndexFile))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", IndexFile, err)
	}
	doc := string(raw)

	titleStart := strings.Index(doc, titleOpen)
	titleEnd := strings.Index(doc, titleClose)
	if titleStart < 0 || titleEnd < titleStart {
		return nil, errors.New(IndexFile + " has no <title>")
	}

	shell := &Shell{
		raw:          raw,
		beforeTitle:  doc[:titleStart],
		afterTitle:   doc[titleEnd+len(titleClose):],
		defaultTitle: html.UnescapeString(strings.TrimSpace(doc[titleStart+len(titleOpen) : titleEnd])),
		csp:          buildCSP(inlineScriptHashes(doc), origins(connectURLs)),
	}
	shell.splitLang()

	return shell, nil
}

// Raw returns index.html unchanged.
func (s *Shell) Raw() []byte {
	return s.raw
}

// DefaultTitle returns the text of the <title> in index.html.
func (s *Shell) DefaultTitle() string {
	return s.defaultTitle
}

// ContentSecurityPolicy returns the CSP for the site pages, with the inline scripts allowed by hash.
func (s *Shell) ContentSecurityPolicy() string {
	return s.csp
}

// Render returns index.html with meta written in place of its <title>.
func (s *Shell) Render(meta Meta) []byte {
	var b strings.Builder
	b.Grow(len(s.raw) + 2048)

	if s.beforeLang != "" {
		lang := s.defaultLang
		if meta.Lang != "" {
			lang = meta.Lang
		}
		b.WriteString(s.beforeLang)
		b.WriteString(html.EscapeString(lang))
	}
	b.WriteString(s.beforeTitle)
	writeHeadTags(&b, meta)
	// The first root element gets the body; an index.html without one is left as is.
	head, tail, found := strings.Cut(s.afterTitle, rootOpen)
	b.WriteString(head)
	if found {
		b.WriteString(rootOpen + meta.Body + tail)
	}

	return []byte(b.String())
}

// splitLang cuts the lang value of <html lang="..."> out of the part before <title>;
// without one the page keeps no lang to replace.
func (s *Shell) splitLang() {
	start := strings.Index(s.beforeTitle, htmlLangMarker)
	if start < 0 {
		return
	}
	valueStart := start + len(htmlLangMarker)
	valueLen := strings.IndexByte(s.beforeTitle[valueStart:], '"')
	if valueLen < 0 {
		return
	}

	s.beforeLang = s.beforeTitle[:valueStart]
	s.defaultLang = s.beforeTitle[valueStart : valueStart+valueLen]
	s.beforeTitle = s.beforeTitle[valueStart+valueLen:]
}

// inlineScriptHashes returns the CSP source of every <script> without src in doc.
func inlineScriptHashes(doc string) []string {
	var hashes []string
	for rest := doc; ; {
		start := strings.Index(rest, scriptOpen)
		if start < 0 {
			return hashes
		}
		rest = rest[start:]
		tagEnd := strings.IndexByte(rest, '>')
		if tagEnd < 0 {
			return hashes
		}
		tag := rest[:tagEnd]
		body := rest[tagEnd+1:]
		end := strings.Index(body, scriptClose)
		if end < 0 {
			return hashes
		}
		if !strings.Contains(tag, " src=") {
			sum := sha256.Sum256([]byte(body[:end]))
			hashes = append(hashes, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
		rest = body[end+len(scriptClose):]
	}
}

// buildCSP joins the fixed directives with the inline script hashes and the connect origins.
func buildCSP(hashes []string, connect []string) string {
	return withSources(scriptSrc, hashes) + "; " + withSources(connectSrc, connect) + "; " + cspRest
}

func withSources(directive string, sources []string) string {
	if len(sources) == 0 {
		return directive
	}

	return directive + " " + strings.Join(sources, " ")
}

// origins returns scheme://host of every http(s) URL in raws, each once.
func origins(raws []string) []string {
	var result []string
	for _, raw := range raws {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			continue
		}
		origin := parsed.Scheme + "://" + parsed.Host
		if !slices.Contains(result, origin) {
			result = append(result, origin)
		}
	}

	return result
}

// writeHeadTags writes the <title> and the tags of meta; empty values are left out.
func writeHeadTags(b *strings.Builder, meta Meta) {
	writeElement(b, "title", meta.Title)
	writeMeta(b, "name", "description", meta.Description)
	if meta.NoIndex {
		writeMeta(b, "name", "robots", "noindex")
	}
	if meta.URL != "" {
		writeLink(b, `rel="canonical"`, meta.URL)
	}
	for _, alt := range meta.Alternates {
		writeLink(b, `rel="alternate" hreflang="`+html.EscapeString(alt.HrefLang)+`"`, alt.URL)
	}

	writeMeta(b, "property", "og:site_name", SiteName)
	writeMeta(b, "property", "og:type", meta.Type)
	writeMeta(b, "property", "og:title", meta.Headline)
	writeMeta(b, "property", "og:description", meta.Description)
	writeMeta(b, "property", "og:url", meta.URL)
	writeMeta(b, "property", "og:image", meta.Image)
	writeMeta(b, "property", "og:locale", meta.Locale)
	writeMeta(b, "property", "article:published_time", formatTime(meta.PublishedTime))
	writeMeta(b, "property", "article:modified_time", formatTime(meta.ModifiedTime))

	card := "summary"
	if meta.Image != "" {
		card = "summary_large_image"
	}
	writeMeta(b, "name", "twitter:card", card)
	if meta.JSONLD != "" {
		b.WriteString("\n    <script type=\"application/ld+json\">" + meta.JSONLD + "</script>")
	}
}

func writeElement(b *strings.Builder, name string, text string) {
	b.WriteString("<" + name + ">" + html.EscapeString(text) + "</" + name + ">")
}

// writeMeta writes <meta attr="key" content="value"> on its own line; an empty value writes nothing.
func writeMeta(b *strings.Builder, attr string, key string, value string) {
	if value == "" {
		return
	}
	b.WriteString("\n    <meta " + attr + `="` + key + `" content="` + html.EscapeString(value) + `">`)
}

func writeLink(b *strings.Builder, attrs string, href string) {
	b.WriteString("\n    <link " + attrs + ` href="` + html.EscapeString(href) + `">`)
}

func formatTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}
