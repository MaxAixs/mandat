package site

import (
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
)

// SiteName is the site title used in og:site_name and after page titles (frontend SITE_NAME).
const SiteName = "МАНДАТ"

// titleSeparator joins a page title and the site name, as the frontend tab title does.
const titleSeparator = " — "

// Open Graph object types.
const (
	TypeArticle = "article"
	TypeWebsite = "website"
)

// newsSegment is the URL segment of article pages.
const newsSegment = "news"

// xDefault is the hreflang value of the page shown when no language matches.
const xDefault = "x-default"

// htmlLangs maps site languages onto BCP 47 codes (frontend LANG_HTML); ua is uk.
var htmlLangs = map[models.Lang]string{models.LangUA: "uk", models.LangRU: "ru", models.LangEN: "en"}

// ogLocales maps site languages onto og:locale values (frontend LANG_LOCALES).
var ogLocales = map[models.Lang]string{models.LangUA: "uk_UA", models.LangRU: "ru_RU", models.LangEN: "en_GB"}

// Meta is what a page writes into the head of index.html; empty fields are left out.
type Meta struct {
	// Title is the full <title>; Headline is og:title without the site name.
	Title    string
	Headline string
	// Description serves both description and og:description.
	Description string
	// Image is an absolute URL.
	Image string
	// URL is the absolute canonical URL, also og:url.
	URL    string
	Type   string
	Lang   string
	Locale string

	PublishedTime *time.Time
	ModifiedTime  *time.Time
	Alternates    []Alternate
	NoIndex       bool
	// JSONLD is a ready-to-inline JSON-LD object; empty writes no script tag.
	JSONLD string
	// Body is ready HTML placed inside the root element until React replaces it.
	Body string
}

// Alternate is one hreflang link.
type Alternate struct {
	HrefLang string
	URL      string
}

// ParseArticlePath recognises /news/<slug> and /<ru|en>/news/<slug>; ua has no prefix.
func ParseArticlePath(path string) (models.Lang, string, bool) {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	lang := models.LangUA
	if len(segments) == 3 {
		lang = models.Lang(segments[0])
		if lang == models.LangUA || !lang.Valid() {
			return "", "", false
		}
		segments = segments[1:]
	}
	if len(segments) != 2 || segments[0] != newsSegment || segments[1] == "" {
		return "", "", false
	}

	return lang, segments[1], true
}

// ArticlePath returns the site path of an article page in lang.
func ArticlePath(lang models.Lang, slug string) string {
	path := "/" + newsSegment + "/" + url.PathEscape(slug)
	if lang == models.LangUA {
		return path
	}

	return "/" + string(lang) + path
}

// ArticleMeta builds the tags of a published article. news is in the language of the text
// shown (news.Language); langs are the languages that have a text of their own. Without
// baseURL the absolute tags (canonical, og:url, hreflang, a relative image) are left out.
func ArticleMeta(baseURL string, news *models.News, langs []models.Lang) Meta {
	textLang := models.Lang(news.Language)
	baseURL = strings.TrimRight(baseURL, "/")

	description := strings.TrimSpace(news.MetaDescription)
	if description == "" {
		description = strings.TrimSpace(news.Description)
	}

	title := strings.TrimSpace(news.TabTitle)
	if title == "" {
		title = news.Title + titleSeparator + SiteName
	}

	meta := Meta{
		Title:         title,
		Headline:      news.Title,
		Description:   description,
		Image:         absoluteURL(baseURL, news.CoverURL),
		Type:          TypeArticle,
		Lang:          htmlLangs[textLang],
		Locale:        ogLocales[textLang],
		PublishedTime: news.PublishedAt,
	}
	if !news.UpdatedAt.IsZero() {
		updated := news.UpdatedAt
		meta.ModifiedTime = &updated
	}
	if baseURL != "" {
		meta.URL = baseURL + ArticlePath(textLang, news.Slug)
		meta.Alternates = alternates(baseURL, news.Slug, langs)
	}
	meta.JSONLD = newsArticleJSON(news, meta)
	meta.Body = articleBody(news)

	return meta
}

// NotFoundMeta is the page of an article that does not exist: the site title, not indexed.
func NotFoundMeta(title string) Meta {
	return Meta{Title: title, Type: TypeWebsite, NoIndex: true}
}

// alternates lists one hreflang link per language and x-default (ua, else the first
// language); a single language needs none.
func alternates(baseURL string, slug string, langs []models.Lang) []Alternate {
	if len(langs) < 2 {
		return nil
	}

	result := make([]Alternate, 0, len(langs)+1)
	fallback := langs[0]
	for _, lang := range langs {
		result = append(result, Alternate{HrefLang: htmlLangs[lang], URL: baseURL + ArticlePath(lang, slug)})
		if lang == models.LangUA {
			fallback = lang
		}
	}

	return append(result, Alternate{HrefLang: xDefault, URL: baseURL + ArticlePath(fallback, slug)})
}

// articleBody is the headline and paragraphs of an article as escaped HTML; the inline
// style keeps it readable for the moment before the app takes over.
func articleBody(news *models.News) string {
	var b strings.Builder
	b.WriteString(`<article style="max-width:810px;margin:0 auto;padding:24px;line-height:2">`)
	b.WriteString("<h1>" + html.EscapeString(news.Title) + "</h1>")
	// Paragraphs are the non-empty lines, as in the frontend's placeMedia.
	for _, line := range strings.Split(news.Text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			b.WriteString("<p>" + html.EscapeString(line) + "</p>")
		}
	}
	b.WriteString("</article>")

	return b.String()
}

// absoluteURL keeps an absolute URL and prefixes a site-relative one with baseURL;
// a relative one without baseURL, or anything else, is dropped.
func absoluteURL(baseURL string, raw string) string {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "https://"), strings.HasPrefix(raw, "http://"):
		return raw
	case strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") && baseURL != "":
		return baseURL + raw
	default:
		return ""
	}
}
