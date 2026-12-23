package site

import (
	"bytes"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
)

// Google News reads articles of the last two days, at most 1000 URLs per sitemap.
const (
	newsSitemapAge   = 48 * time.Hour
	newsSitemapLimit = 1000
)

// PageInfo is the server-side metadata of a static site route.
type PageInfo struct {
	Title       string
	Description string
}

// pageRoutes maps every known static route to its metadata; admin routes are noindex.
var pageRoutes = map[string]PageInfo{
	"":                              {"МАНДАТ — новини, інсайди, аналітика", "Незалежне українське онлайн-медіа: новини політики, економіки, міжнародних подій, регіонів і спорту."},
	"economics":                     {"Економіка — МАНДАТ", "Економічні новини України та світу: ринки, бізнес, фінанси та курси валют."},
	"sport":                         {"Спорт — МАНДАТ", "Спортивні новини України та світу: матчі, результат, трансфери."},
	"international":                 {"Міжнародні новини — МАНДАТ", "Світові події та міжнародна політика крізь призму українських інтересів."},
	"politics":                      {"Політика — МАНДАТ", "Новини української політики: влада, рішення, заяви та аналітика."},
	"regional":                      {"Регіональні новини — МАНДАТ", "Новини регіонів України: місцева влада, події та життя громад."},
	"interview":                     {"Інтерв'ю — МАНДАТ", "Інтерв'ю з людьми, які впливають на порядок денний в Україні та світі."},
	"news":                          {"Стрічка новин — МАНДАТ", "Оперативні новини України та світу від редакції МАНДАТ."},
	"rules":                         {"Правила використання матеріалів — МАНДАТ", "Умови використання матеріалів сайту «МАНДАТ»."},
	"advertising":                   {"Реклама — МАНДАТ", "Розміщення реклами та партнерських матеріалів на сайті «МАНДАТ»."},
	"advertising/banners":           {"Банерна реклама — МАНДАТ", "Формати та вимоги до банерної реклами на сайті «МАНДАТ»."},
	"advertising/longreads":         {"Лонгріди — МАНДАТ", "Формати лонгрідів та спецпроєктів на сайті «МАНДАТ»."},
	"advertising/partner-materials": {"Партнерські матеріали — МАНДАТ", "Партнерські матеріали та формати PROMOTED на сайті «МАНДАТ»."},
	"advertising/client-projects":   {"Проєкти під клієнта — МАНДАТ", "Індивідуальні проєкти під клієнта на сайті «МАНДАТ»."},
	"contacts":                      {"Контакти — МАНДАТ", "Контакти редакції «МАНДАТ»: email, соціальні мережі та месенджери."},
	"search":                        {"Пошук — МАНДАТ", "Пошук новин на сайті «МАНДАТ»."},
	"about":                         {"Про нас — МАНДАТ", "Хто ми, як працює редакція «МАНДАТ» і яких принципів дотримується."},
	"editorial-policy":              {"Редакційна політика — МАНДАТ", "Правила роботи редакції «МАНДАТ», виправлення помилок і відокремлення реклами."},
}

// adminRoutes are the staff routes; they are served but never indexed.
var adminRoutes = map[string]string{
	"admin":       "Адміністрація — МАНДАТ",
	"admin/login": "Вхід до адміністрації — МАНДАТ",
}

// sitemapRoutes are the public static routes included in sitemap.xml (search and admin omitted).
var sitemapRoutes = []string{
	"", "economics", "sport", "international", "politics", "regional", "interview",
	"news", "rules", "advertising", "advertising/banners", "advertising/longreads",
	"advertising/partner-materials", "advertising/client-projects",
	"contacts", "about", "editorial-policy",
}

// ParseLangPath strips the /ru or /en language prefix and returns the language and route.
func ParseLangPath(path string) (models.Lang, string, bool) {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return models.LangUA, "", true
	}

	segments := strings.Split(trimmed, "/")
	switch models.Lang(segments[0]) {
	case models.LangRU, models.LangEN:
		return models.Lang(segments[0]), strings.Join(segments[1:], "/"), true
	default:
		return models.LangUA, trimmed, true
	}
}

// PageMeta builds the tags of a known static route; unknown routes return false.
func PageMeta(baseURL string, lang models.Lang, route string) (Meta, bool) {
	if title, ok := adminRoutes[route]; ok {
		return Meta{Title: title, Type: TypeWebsite, Lang: htmlLangs[models.LangUA], Locale: ogLocales[models.LangUA], NoIndex: true}, true
	}
	info, ok := pageRoutes[route]
	if !ok {
		return Meta{}, false
	}

	baseURL = strings.TrimRight(baseURL, "/")
	url := pageURL(baseURL, lang, route)

	return Meta{
		Title:       info.Title,
		Headline:    info.Title,
		Description: info.Description,
		URL:         url,
		Type:        TypeWebsite,
		Lang:        htmlLangs[lang],
		Locale:      ogLocales[lang],
	}, true
}

// Robots returns the public robots.txt content with the sitemap reference.
func Robots(baseURL string) []byte {
	baseURL = strings.TrimRight(baseURL, "/")

	return []byte(fmt.Sprintf("User-agent: *\nAllow: /\n\nSitemap: %s/sitemap.xml\nSitemap: %s/news-sitemap.xml\n",
		baseURL, baseURL))
}

// Sitemap returns sitemap.xml with every public static page in each language and every
// published article, dated, in the languages it is available in.
func Sitemap(baseURL string, entries []models.SitemapArticle) []byte {
	baseURL = strings.TrimRight(baseURL, "/")
	seen := map[string]bool{}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")

	writeLoc := func(loc string, modified time.Time) {
		if seen[loc] {
			return
		}
		seen[loc] = true
		b.WriteString("  <url><loc>" + html.EscapeString(loc) + "</loc>")
		if !modified.IsZero() {
			b.WriteString("<lastmod>" + formatTime(&modified) + "</lastmod>")
		}
		b.WriteString("</url>\n")
	}

	for _, lang := range models.Langs {
		for _, route := range sitemapRoutes {
			writeLoc(pageURL(baseURL, lang, route), time.Time{})
		}
	}
	for _, entry := range entries {
		for _, lang := range entry.Langs {
			writeLoc(baseURL+ArticlePath(lang, entry.Slug), entry.UpdatedAt)
		}
	}

	b.WriteString("</urlset>\n")

	return b.Bytes()
}

// NewsSitemap returns the Google News sitemap: the articles published in the two days
// before now, one URL per language.
func NewsSitemap(baseURL string, entries []models.SitemapArticle, now time.Time) []byte {
	baseURL = strings.TrimRight(baseURL, "/")
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" ` +
		`xmlns:news="http://www.google.com/schemas/sitemap-news/0.9">` + "\n")

	count := 0
	for _, entry := range entries {
		published := entry.PublishedAt
		if published == nil || published.After(now) || now.Sub(*published) > newsSitemapAge {
			continue
		}
		for _, lang := range entry.Langs {
			title := entry.Titles[lang]
			if title == "" || count == newsSitemapLimit {
				continue
			}
			count++
			b.WriteString("  <url><loc>" + html.EscapeString(baseURL+ArticlePath(lang, entry.Slug)) + "</loc>" +
				"<news:news><news:publication><news:name>" + html.EscapeString(SiteName) + "</news:name>" +
				"<news:language>" + htmlLangs[lang] + "</news:language></news:publication>" +
				"<news:publication_date>" + formatTime(published) + "</news:publication_date>" +
				"<news:title>" + html.EscapeString(title) + "</news:title></news:news></url>\n")
		}
	}

	b.WriteString("</urlset>\n")

	return b.Bytes()
}

// pageURL joins baseURL with the localized path of a static route.
func pageURL(baseURL string, lang models.Lang, route string) string {
	prefix := ""
	if lang != models.LangUA {
		prefix = "/" + string(lang)
	}
	switch {
	case route == "" && prefix == "":
		return baseURL + "/"
	case route == "":
		return baseURL + prefix
	default:
		return baseURL + prefix + "/" + route
	}
}
